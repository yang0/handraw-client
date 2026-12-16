package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func TestParseFormatAndMergeTopicsText(t *testing.T) {
	raw := "\uFEFF# 手绘风 · 选题清单\n" +
		"# persona: 穿搭博主\n" +
		"# default_count: 5\n" +
		"# style_strategy: pool_ai\n\n" +
		"梨形身材秋冬大衣避坑指南 | 6\n" +
		"小个子通勤羽绒服叠穿公式 | 4 | FA-002\n" +
		"平价毛衣实测对比\t7\tFA-013\n" +
		"早八5分钟极简胶囊衣橱 (8图)\n" +
		"北方暖气房室内外温差穿搭\n" +
		"超长张数限制测试 | 99\n"

	items, meta := ParseTopicsText(raw, 6)
	if meta.Persona != "穿搭博主" || meta.DefaultCount != 5 || meta.StyleStrategy != StyleStrategyPoolAI {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if len(items) != 6 {
		t.Fatalf("expected 6 parsed items, got %d", len(items))
	}
	if items[0].Topic != "梨形身材秋冬大衣避坑指南" || items[0].ImageCount != 6 || items[0].StyleOverride != "" {
		t.Fatalf("item 0 mismatch: %+v", items[0])
	}
	if items[1].Topic != "小个子通勤羽绒服叠穿公式" || items[1].ImageCount != 4 || items[1].StyleOverride != "FA-002" {
		t.Fatalf("item 1 mismatch: %+v", items[1])
	}
	if items[2].Topic != "平价毛衣实测对比" || items[2].ImageCount != 7 || items[2].StyleOverride != "FA-013" {
		t.Fatalf("item 2 mismatch: %+v", items[2])
	}
	if items[3].Topic != "早八5分钟极简胶囊衣橱" || items[3].ImageCount != 8 {
		t.Fatalf("item 3 inline count mismatch: %+v", items[3])
	}
	if items[4].Topic != "北方暖气房室内外温差穿搭" || items[4].ImageCount != 5 {
		t.Fatalf("item 4 default_count fallback mismatch: %+v", items[4])
	}
	if items[5].ImageCount != 12 {
		t.Fatalf("expected imageCount clamped to 12, got %d", items[5].ImageCount)
	}

	formatted := FormatTopicsText("穿搭博主", 5, StyleStrategyPoolAI, items)
	reparsed, reparsedMeta := ParseTopicsText(formatted, 6)
	if reparsedMeta.DefaultCount != 5 || len(reparsed) != len(items) {
		t.Fatalf("round-trip mismatch: meta=%+v len=%d", reparsedMeta, len(reparsed))
	}
	if reparsed[1].StyleOverride != "FA-002" || reparsed[2].StyleOverride != "FA-013" {
		t.Fatalf("style overrides lost in round-trip: %+v %+v", reparsed[1], reparsed[2])
	}

	// Incremental merge must preserve already-done items intact while updating pending items.
	existing := []BatchTopicItem{
		{ID: "tp_done_1", Topic: "梨形身材秋冬大衣避坑指南", ImageCount: 6, Enabled: true, Status: "done", RunID: "run_1", PostID: "post_1", ResolvedStyle: "FA-001"},
		{ID: "tp_pend_2", Topic: "小个子通勤羽绒服叠穿公式", ImageCount: 4, Enabled: true, Status: "pending"},
	}
	incoming := []BatchTopicItem{
		{Topic: "梨形身材秋冬大衣避坑指南", ImageCount: 3, StyleOverride: "FA-999", Enabled: true},
		{Topic: "小个子通勤羽绒服叠穿公式", ImageCount: 8, StyleOverride: "FA-002", Enabled: true},
		{Topic: "新增的第3条选题", ImageCount: 5, Enabled: true},
	}
	merged := MergeBatchTopicItems(existing, incoming, 6)
	if len(merged) != 3 {
		t.Fatalf("expected 3 merged items, got %d", len(merged))
	}
	if merged[0].ID != "tp_done_1" || merged[0].Status != "done" || merged[0].PostID != "post_1" || merged[0].ImageCount != 6 {
		t.Fatalf("done item should remain untouched on re-import, got %+v", merged[0])
	}
	if merged[1].ID != "tp_pend_2" || merged[1].ImageCount != 8 || merged[1].StyleOverride != "FA-002" {
		t.Fatalf("pending item should update cleanly, got %+v", merged[1])
	}
	if merged[2].Topic != "新增的第3条选题" || merged[2].Status != "pending" {
		t.Fatalf("new item mismatch: %+v", merged[2])
	}
}

func TestXHSBatchPersonaAndTopicFileEndpoints(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/personas", nil)
	if rrList.Code != 200 || !strings.Contains(rrList.Body.String(), "preset_pet") {
		t.Fatalf("expected builtin personas, got %d %s", rrList.Code, rrList.Body.String())
	}

	rrSave := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/personas", map[string]any{
		"name":              "柯基博主测试",
		"niche":             "宠物博主（柯基养狗避坑）",
		"audience":          "新手狗家长",
		"tone":              "真实体验",
		"defaultImageCount": 6,
	})
	if rrSave.Code != 200 {
		t.Fatalf("save persona failed: %d %s", rrSave.Code, rrSave.Body.String())
	}
	var saved struct {
		Persona PersonaProfile `json:"persona"`
	}
	_ = json.Unmarshal(rrSave.Body.Bytes(), &saved)
	if saved.Persona.ID == "" {
		t.Fatalf("expected saved persona ID")
	}

	rrDelPreset := doReq(t, h, srv.Token, http.MethodDelete, "/api/canvas/personas/preset_pet", nil)
	if rrDelPreset.Code != 400 {
		t.Fatalf("expected 400 deleting builtin preset, got %d", rrDelPreset.Code)
	}
	rrDelCustom := doReq(t, h, srv.Token, http.MethodDelete, "/api/canvas/personas/"+saved.Persona.ID, nil)
	if rrDelCustom.Code != 200 {
		t.Fatalf("delete custom persona failed: %d %s", rrDelCustom.Code, rrDelCustom.Body.String())
	}

	// Custom blank persona defaults saved name to niche and never keeps __custom__ as ID
	rrCustom := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/personas", map[string]any{
		"id":    "__custom__",
		"name":  "",
		"niche": "咖啡器材测评博主（家用半自动与手冲入门）",
	})
	if rrCustom.Code != 200 {
		t.Fatalf("save custom blank persona failed: %d %s", rrCustom.Code, rrCustom.Body.String())
	}
	var savedCustom struct {
		Persona PersonaProfile `json:"persona"`
	}
	_ = json.Unmarshal(rrCustom.Body.Bytes(), &savedCustom)
	if !strings.HasPrefix(savedCustom.Persona.ID, "pers_") {
		t.Fatalf("expected pers_ ID for __custom__, got %q", savedCustom.Persona.ID)
	}
	if savedCustom.Persona.Name != "咖啡器材测评博主（家用半自动与手冲入门）" {
		t.Fatalf("expected name derived from niche, got %q", savedCustom.Persona.Name)
	}

	// Editing a builtin preset's niche without changing name still uses the new niche as title
	rrEditedBuiltin := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/personas", map[string]any{
		"id":    "preset_fashion",
		"name":  "穿搭博主 · 显瘦通勤与胶囊衣橱",
		"niche": "极简旅行收纳博主（轻装出行与打包清单）",
	})
	if rrEditedBuiltin.Code != 200 {
		t.Fatalf("save edited builtin persona failed: %d %s", rrEditedBuiltin.Code, rrEditedBuiltin.Body.String())
	}
	var savedEdited struct {
		Persona PersonaProfile `json:"persona"`
	}
	_ = json.Unmarshal(rrEditedBuiltin.Body.Bytes(), &savedEdited)
	if !strings.HasPrefix(savedEdited.Persona.ID, "pers_") {
		t.Fatalf("expected new pers_ ID when saving modified builtin, got %q", savedEdited.Persona.ID)
	}
	if savedEdited.Persona.Name != "极简旅行收纳博主（轻装出行与打包清单）" {
		t.Fatalf("expected modified builtin name to switch to niche, got %q", savedEdited.Persona.Name)
	}

	// Export & re-import topic .txt file
	exportDir := t.TempDir()
	rrExp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/topics/export-file", map[string]any{
		"personaLabel":  "宠物博主",
		"defaultCount":  6,
		"styleStrategy": "pool_round_robin",
		"dir":           exportDir,
		"filename":      "pet_topics",
		"items": []map[string]any{
			{"topic": "幼犬接回家前7天必避5个坑", "imageCount": 6, "enabled": true},
			{"topic": "狗粮配料表3步看懂真假肉", "imageCount": 4, "styleOverride": "FA-002", "enabled": true},
		},
	})
	if rrExp.Code != 200 {
		t.Fatalf("export topics failed: %d %s", rrExp.Code, rrExp.Body.String())
	}
	var expResp struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(rrExp.Body.Bytes(), &expResp)
	if _, err := os.Stat(expResp.Path); err != nil {
		t.Fatalf("exported topics file missing: %v", err)
	}

	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/topics/import-file", map[string]any{
		"path":         expResp.Path,
		"defaultCount": 6,
	})
	if rrImp.Code != 200 {
		t.Fatalf("import topics failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Items []BatchTopicItem `json:"items"`
		Meta  TopicsTextMeta   `json:"meta"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)
	if len(impResp.Items) != 2 || impResp.Items[1].StyleOverride != "FA-002" || impResp.Meta.StyleStrategy != StyleStrategyPoolRoundRobin {
		t.Fatalf("unexpected imported topics: %+v meta=%+v", impResp.Items, impResp.Meta)
	}
}

func TestXHSBatchStyleStrategies(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	prevPack := resources.Current()
	resources.SetCurrent(&resources.Pack{
		Styles: []resources.Style{
			{Number: "FA-001", NameZh: "温柔彩铅", Source: "official", Unlocked: true},
			{Number: "FA-002", NameZh: "治愈水彩", Source: "official", Unlocked: true},
			{Number: "EX-999", NameZh: "未解锁独占", Source: "exclusive", Unlocked: false},
		},
	})
	t.Cleanup(func() { resources.SetCurrent(prevPack) })

	runner := srv.xhsBatch()
	baseDoc := &XHSBatchDoc{
		StylePool: []string{"FA-001", "FA-002"},
		VisualConfig: BatchVisualConfig{
			Style1: "FA-001",
		},
		Items: []BatchTopicItem{
			{ID: "t1", Topic: "主题1", Enabled: true},
			{ID: "t2", Topic: "主题2", Enabled: true},
			{ID: "t3", Topic: "主题3", StyleOverride: "MY-S-007", Enabled: true},
		},
	}

	// 1. Single fixed style
	baseDoc.StyleStrategy = StyleStrategySingle
	if code, _, _ := runner.resolveDeterministicStyle(context.Background(), baseDoc, 0); code != "FA-001" {
		t.Fatalf("single strategy expected FA-001, got %q", code)
	}
	// Per-topic override takes precedence in any mode
	if code, _, _ := runner.resolveDeterministicStyle(context.Background(), baseDoc, 2); code != "MY-S-007" {
		t.Fatalf("styleOverride expected MY-S-007, got %q", code)
	}

	// 2. Pool round-robin
	baseDoc.StyleStrategy = StyleStrategyPoolRoundRobin
	c0, _, _ := runner.resolveDeterministicStyle(context.Background(), baseDoc, 0)
	c1, _, _ := runner.resolveDeterministicStyle(context.Background(), baseDoc, 1)
	if c0 != "FA-001" || c1 != "FA-002" {
		t.Fatalf("pool round-robin expected FA-001 then FA-002, got %q, %q", c0, c1)
	}

	// 3. Pool AI passes only pool candidates
	baseDoc.StyleStrategy = StyleStrategyPoolAI
	fixed, _, cands := runner.resolveDeterministicStyle(context.Background(), baseDoc, 0)
	if fixed != "" || len(cands) != 2 {
		t.Fatalf("pool_ai expected 2 pool candidates, got fixed=%q len=%d", fixed, len(cands))
	}

	// 4. AI Auto excludes locked exclusive styles
	baseDoc.StyleStrategy = StyleStrategyAIAuto
	_, _, autoCands := runner.resolveDeterministicStyle(context.Background(), baseDoc, 0)
	for _, st := range autoCands {
		if st.Number == "EX-999" {
			t.Fatalf("ai_auto must exclude locked exclusive style EX-999")
		}
	}

	// 5. Pinned resolvedStyle never drifts on resume
	baseDoc.Items[0].ResolvedStyle = "FA-002"
	if code, _, _ := runner.resolveDeterministicStyle(context.Background(), baseDoc, 0); code != "FA-002" {
		t.Fatalf("pinned resolvedStyle drifted to %q", code)
	}
}

func setupMockOpenAIForBatch(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	var textHits atomic.Int32
	var imgHits atomic.Int32
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			textHits.Add(1)
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			sysMsg := ""
			if len(req.Messages) > 0 {
				sysMsg = req.Messages[0].Content
			}
			reply := ""
			if strings.Contains(sysMsg, "分镜") {
				reply = `{"style":"FA-002","styleReason":"暖色调治愈水彩更贴合","slides":[{"role":"cover","title":"封面","theme":"治愈系封面画面","text":"封面主标题"},{"role":"body","title":"要点1","theme":"第1个干货步骤画面","text":"要点1文字"}]}`
			} else if strings.Contains(sysMsg, "爆款选题") {
				reply = `{"topics":[{"topic":"柯基换季掉毛3步护理法","angle":"实操清单","imageCount":4},{"topic":"新手狗粮避坑指南","angle":"配料表拆解","imageCount":6}]}`
			} else {
				reply = `{"titles":["实测有效的避坑指南！","新手必看清单"],"content":"干货正文内容，呼应每张配图。","tags":["宠物干货","新手养狗"]}`
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"content": reply}},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/images/generations"), strings.HasSuffix(r.URL.Path, "/images/edits"):
			imgHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"b64_json": tinyPNG}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mockAPI.Close)

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockxhs",
			Name:    "MockXHS",
			Kind:    "openai",
			Purpose: "both",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models: []settings.Model{
				{ID: "txt-1", Label: "Txt 1", Kind: "text"},
				{ID: "img-1", Label: "Img 1", Kind: "image"},
			},
		})
		return nil
	})
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}
	_ = secrets.Set("provider:mockxhs", "sk-test-key")
	// Make sure mock PNG decode works in fitRatio34JPEG
	_, _ = base64.StdEncoding.DecodeString(tinyPNG)
	return mockAPI, &textHits, &imgHits
}

func waitForBatchStatus(t *testing.T, srv *Server, batchID string, wantStatuses ...string) *XHSBatchDoc {
	t.Helper()
	want := map[string]bool{}
	for _, s := range wantStatuses {
		want[s] = true
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		b, err := srv.xhsBatch().loadDoc(batchID)
		if err == nil && want[b.Status] {
			return b
		}
		time.Sleep(40 * time.Millisecond)
	}
	b, _ := srv.xhsBatch().loadDoc(batchID)
	t.Fatalf("timed out waiting for batch %s to reach %v (current=%+v)", batchID, wantStatuses, b)
	return nil
}

func TestXHSBatchCanaryPauseResumeExportAndStartupRecovery(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, _, imgHits := setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)

	h := srv.Handler()

	// 1. Test AI batch topics generation endpoint
	rrGen := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/topics/generate", map[string]any{
		"persona":           map[string]any{"name": "宠物博主", "niche": "柯基科学喂养"},
		"count":             2,
		"defaultImageCount": 4,
		"modelRef":          "mockxhs:txt-1",
	})
	if rrGen.Code != 200 || !strings.Contains(rrGen.Body.String(), "柯基换季掉毛3步护理法") {
		t.Fatalf("topics generate failed: %d %s", rrGen.Code, rrGen.Body.String())
	}

	// 2. Start 3-topic batch in canary mode + pool_ai style strategy
	rrStart := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/start", map[string]any{
		"title":         "柯基批量小红书",
		"gateMode":      "canary",
		"styleStrategy": "pool_ai",
		"stylePool":     []string{"FA-001", "FA-002"},
		"onError":       "pause",
		"persona":       map[string]any{"name": "宠物博主", "niche": "柯基科学喂养", "tone": "真实体验", "defaultImageCount": 2},
		"visualConfig":  map[string]any{"modelRef": "mockxhs:img-1", "resolution": "1k", "ratio": "3:4"},
		"copyConfig":    map[string]any{"platform": "xiaohongshu", "tone": "真实体验", "modelRef": "mockxhs:txt-1"},
		"items": []map[string]any{
			{"id": "tp_1", "topic": "柯基掉毛3步护理", "imageCount": 2, "enabled": true},
			{"id": "tp_2", "topic": "幼犬狗粮配料表避坑", "imageCount": 2, "enabled": true},
			{"id": "tp_3", "topic": "新手遛狗牵引绳挑选", "imageCount": 2, "enabled": true},
		},
	})
	if rrStart.Code != 200 {
		t.Fatalf("batch start failed: %d %s", rrStart.Code, rrStart.Body.String())
	}
	var startResp struct {
		Batch XHSBatchDoc `json:"batch"`
	}
	_ = json.Unmarshal(rrStart.Body.Bytes(), &startResp)
	batchID := startResp.Batch.ID

	// Should automatically pause after topic 1 completes!
	afterCanary := waitForBatchStatus(t, srv, batchID, "paused_canary")
	if afterCanary.Items[0].Status != "done" || afterCanary.Items[0].PostID == "" || afterCanary.Items[0].ResolvedStyle != "FA-002" {
		t.Fatalf("canary topic 0 unexpected: %+v", afterCanary.Items[0])
	}
	if afterCanary.Items[1].Status != "pending" || afterCanary.Items[2].Status != "pending" {
		t.Fatalf("topics 1 and 2 should remain pending during canary pause: %+v %+v", afterCanary.Items[1], afterCanary.Items[2])
	}

	// 3. Mid-flight edit while paused: modify topic 3 title & image count to 3!
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+batchID+"/items", map[string]any{
		"items": []map[string]any{
			{"id": "tp_1", "topic": "柯基掉毛3步护理", "imageCount": 2, "enabled": true},
			{"id": "tp_2", "topic": "幼犬狗粮配料表避坑", "imageCount": 2, "enabled": true},
			{"id": "tp_3", "topic": "新手遛狗防爆冲胸背带推荐", "imageCount": 3, "enabled": true},
		},
	})
	if rrPatch.Code != 200 {
		t.Fatalf("patch items failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}

	// 4. Resume and wait for full completion
	rrRes := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/resume", nil)
	if rrRes.Code != 200 {
		t.Fatalf("resume failed: %d %s", rrRes.Code, rrRes.Body.String())
	}
	doneDoc := waitForBatchStatus(t, srv, batchID, "completed")
	for i, it := range doneDoc.Items {
		if it.Status != "done" || it.PostID == "" || it.RunID == "" {
			t.Fatalf("topic %d not completed cleanly: %+v", i, it)
		}
	}
	if len(doneDoc.Items[2].PlanSlides) != 3 {
		t.Fatalf("mid-flight edited topic 3 expected 3 slides, got %d", len(doneDoc.Items[2].PlanSlides))
	}
	// Total images generated: 2 + 2 + 3 = 7 (topic 1 was NOT re-generated on resume!)
	if got := imgHits.Load(); got != 7 {
		t.Fatalf("expected exactly 7 image generations (no duplicate topic 1), got %d", got)
	}

	// 5. Batch export all 3 posts
	exportDest := t.TempDir()
	rrExpAll := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/export-all", map[string]any{
		"dest": exportDest,
	})
	if rrExpAll.Code != 200 {
		t.Fatalf("export-all failed: %d %s", rrExpAll.Code, rrExpAll.Body.String())
	}
	var expAll struct {
		Count int      `json:"count"`
		Dirs  []string `json:"dirs"`
	}
	_ = json.Unmarshal(rrExpAll.Body.Bytes(), &expAll)
	if expAll.Count != 3 || len(expAll.Dirs) != 3 {
		t.Fatalf("expected 3 exported note dirs, got %+v", expAll)
	}
	for _, d := range expAll.Dirs {
		if _, err := os.Stat(filepath.Join(d, "笔记文案.txt")); err != nil {
			t.Fatalf("missing 笔记文案.txt in %s", d)
		}
		if _, err := os.Stat(filepath.Join(d, "01.jpg")); err != nil {
			t.Fatalf("missing 01.jpg in %s", d)
		}
	}

	// 6. Test partial retry (copy only) preserves runId & images without re-generating images
	prevImgHits := imgHits.Load()
	rrRetryCopy := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/items/tp_1/retry", map[string]any{
		"stage": "copy",
	})
	if rrRetryCopy.Code != 200 {
		t.Fatalf("retry copy failed: %d %s", rrRetryCopy.Code, rrRetryCopy.Body.String())
	}
	_ = waitForBatchStatus(t, srv, batchID, "completed")
	if imgHits.Load() != prevImgHits {
		t.Fatalf("copy-only retry should not trigger any new image generation")
	}

	// 7. Test crash/restart startup recovery: mark a doc "running" and call RecoverOnStartup
	srv.xhsBatch().mu.Lock()
	simDoc, _ := srv.xhsBatch().loadDoc(batchID)
	simDoc.Status = "running"
	simDoc.Items[1].Status = "planning"
	_ = srv.xhsBatch().saveDocLocked(simDoc)
	srv.xhsBatch().mu.Unlock()

	if n := srv.xhsBatch().RecoverOnStartup(); n != 1 {
		t.Fatalf("expected 1 recovered batch on startup, got %d", n)
	}
	rec, _ := srv.xhsBatch().loadDoc(batchID)
	if rec.Status != "paused_recovered" || rec.Items[1].Status != "pending" {
		t.Fatalf("unexpected recovered state: status=%q item1=%q", rec.Status, rec.Items[1].Status)
	}
}

func TestXHSBatchPlanFirstGate(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, _, imgHits := setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)

	h := srv.Handler()
	rrStart := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/start", map[string]any{
		"title":         "全审分镜测试",
		"gateMode":      "plan_first",
		"styleStrategy": "single",
		"persona":       map[string]any{"name": "效率博主", "niche": "AI 工具", "defaultImageCount": 2},
		"visualConfig":  map[string]any{"modelRef": "mockxhs:img-1", "style1": "FA-001", "resolution": "1k", "ratio": "3:4"},
		"copyConfig":    map[string]any{"platform": "xiaohongshu", "modelRef": "mockxhs:txt-1"},
		"items": []map[string]any{
			{"id": "p1", "topic": "AI 提效技巧 1", "imageCount": 2, "enabled": true},
			{"id": "p2", "topic": "AI 提效技巧 2", "imageCount": 2, "enabled": true},
		},
	})
	if rrStart.Code != 200 {
		t.Fatalf("start plan_first failed: %d %s", rrStart.Code, rrStart.Body.String())
	}
	var startResp struct {
		Batch XHSBatchDoc `json:"batch"`
	}
	_ = json.Unmarshal(rrStart.Body.Bytes(), &startResp)

	planned := waitForBatchStatus(t, srv, startResp.Batch.ID, "paused_plan_review")
	if imgHits.Load() != 0 {
		t.Fatalf("plan_first must not generate any images before user approval, got %d", imgHits.Load())
	}
	if planned.Items[0].Status != "plan_ready" || planned.Items[1].Status != "plan_ready" {
		t.Fatalf("expected all enabled topics plan_ready, got %q %q", planned.Items[0].Status, planned.Items[1].Status)
	}

	// Approve plan and resume -> should generate 4 images and complete
	rrRes := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+startResp.Batch.ID+"/resume", nil)
	if rrRes.Code != 200 {
		t.Fatalf("resume plan_first failed: %d %s", rrRes.Code, rrRes.Body.String())
	}
	done := waitForBatchStatus(t, srv, startResp.Batch.ID, "completed")
	if imgHits.Load() != 4 || done.Items[0].PostID == "" || done.Items[1].PostID == "" {
		t.Fatalf("expected 4 images and 2 posts after approval, got imgs=%d items=%+v", imgHits.Load(), done.Items)
	}
}

func TestXHSBatchAIAutoSkipsSiteOnlyStylesAndResumeAppliesUpdatedPool(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, _, imgHits := setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)

	// Seed a protected exclusive style (FC-027, promptHidden & siteModelOnly, even if unlocked)
	// plus a locked community style (CS-999) into the cached community catalog.
	snap := communityCatalogSnapshot{
		Styles: []resources.Style{
			{
				Number:        "FC-027",
				NameZh:        "电影感颗粒极简光影平涂",
				Source:        "exclusive",
				PromptHidden:  true,
				SiteModelOnly: true,
				Unlocked:      true,
			},
			{
				Number:        "CS-999",
				NameZh:        "未解锁社区画风",
				Source:        "community",
				PromptHidden:  true,
				SiteModelOnly: true,
				Unlocked:      false,
			},
		},
	}
	rawSnap, _ := json.Marshal(snap)
	cacheKey := communityCatalogCacheKey + ":" + srv.Site.Base() + ":" + srv.Site.TokenFingerprint()
	srv.setMarketCache(cacheKey, rawSnap)

	// 1. Non-site model (BYOK) must NEVER see FC-027 or CS-999 in eligibleStyles / ai_auto candidates.
	byokEligible := srv.xhsBatch().eligibleStyles(ctx, "mockxhs:img-1")
	for _, st := range byokEligible {
		if st.Number == "FC-027" || st.Number == "CS-999" {
			t.Fatalf("BYOK model must not include protected style %s in eligibleStyles", st.Number)
		}
	}
	// Site model may see unlocked FC-027, but must still exclude locked CS-999.
	siteEligible := srv.xhsBatch().eligibleStyles(ctx, "site:gemini-2.5")
	foundFC, foundCS := false, false
	for _, st := range siteEligible {
		if st.Number == "FC-027" {
			foundFC = true
		}
		if st.Number == "CS-999" {
			foundCS = true
		}
	}
	if !foundFC || foundCS {
		t.Fatalf("expected site model to include unlocked FC-027 and exclude locked CS-999, got foundFC=%v foundCS=%v", foundFC, foundCS)
	}

	// 2. Simulate a batch where Topic 1 previously failed with stale ResolvedStyle="FC-027"
	// and PlanSlides already generated.
	sim := XHSBatchDoc{
		ID:            "xhsb_stale_fc027",
		Title:         "风格替换续跑回归",
		Status:        "paused_error",
		PauseReason:   "第 1 篇出图失败：官网独占资源 FC-027 已隐藏提示词",
		GateMode:      GateAuto,
		StyleStrategy: StyleStrategyAIAuto,
		OnError:       OnErrorPause,
		Persona:       PersonaProfile{Name: "测试博主", Niche: "极简电影感穿搭", DefaultImageCount: 2},
		VisualConfig:  BatchVisualConfig{ModelRef: "mockxhs:img-1", Style1: "FA-001", Resolution: "1k", Ratio: "3:4"},
		CopyConfig:    BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mockxhs:txt-1"},
		Items: []BatchTopicItem{
			{
				ID:            "tp_fail_1",
				Index:         0,
				Topic:         "极简光影秋冬大衣怎么搭",
				ImageCount:    2,
				Enabled:       true,
				Status:        "failed",
				Error:         "官网独占资源 FC-027《电影感颗粒极简光影平涂》已隐藏提示词",
				ResolvedStyle: "FC-027",
				StyleReason:   "旧的AI推荐",
				PlanSlides: []BatchSlidePlan{
					{Index: 0, Role: "cover", Title: "封面", Theme: "秋冬大衣极简手绘封面", Text: "极简大衣公式"},
					{Index: 1, Role: "body", Title: "要点1", Theme: "版型与材质手绘拆解", Text: "看肩线和克重"},
				},
			},
		},
	}
	srv.xhsBatch().mu.Lock()
	if err := srv.xhsBatch().saveDocLocked(&sim); err != nil {
		srv.xhsBatch().mu.Unlock()
		t.Fatalf("saveDocLocked failed: %v", err)
	}
	srv.xhsBatch().mu.Unlock()

	// 3. User switches to stylePool ["FA-002"] (pool_round_robin) via PATCH and clicks Resume.
	h := srv.Handler()
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+sim.ID+"/items", map[string]any{
		"styleStrategy": "pool_round_robin",
		"stylePool":     []string{"FA-002"},
	})
	if rrPatch.Code != 200 {
		t.Fatalf("patch stylePool failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}

	rrResume := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+sim.ID+"/resume", nil)
	if rrResume.Code != 200 {
		t.Fatalf("resume after stylePool update failed: %d %s", rrResume.Code, rrResume.Body.String())
	}
	done := waitForBatchStatus(t, srv, sim.ID, "completed")
	if done.Items[0].ResolvedStyle != "FA-002" {
		t.Fatalf("expected updated style FA-002 after resume, got %q", done.Items[0].ResolvedStyle)
	}
	if done.Items[0].Status != "done" || done.Items[0].PostID == "" || imgHits.Load() != 2 {
		t.Fatalf("expected completed topic with 2 images and post, got status=%q post=%q imgs=%d", done.Items[0].Status, done.Items[0].PostID, imgHits.Load())
	}
}

func TestXHSBatchRecoverableExcludesRunning(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	runner := srv.xhsBatch()
	runner.mu.Lock()
	_ = runner.saveDocLocked(&XHSBatchDoc{ID: "bat_run_1", Title: "正在运行", Status: "running"})
	_ = runner.saveDocLocked(&XHSBatchDoc{ID: "bat_pause_1", Title: "异常暂停", Status: "paused_error"})
	_ = runner.saveDocLocked(&XHSBatchDoc{ID: "bat_done_1", Title: "已完成", Status: "completed"})
	runner.mu.Unlock()

	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/batches?recoverable=1", nil)
	if rr.Code != 200 {
		t.Fatalf("list recoverable batches failed: %d %s", rr.Code, rr.Body.String())
	}
	var parsed struct {
		Items []struct {
			Batch XHSBatchDoc `json:"batch"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if len(parsed.Items) != 1 || parsed.Items[0].Batch.ID != "bat_pause_1" {
		t.Fatalf("expected only paused_error batch in recoverable=1, got %+v", parsed.Items)
	}
}

func TestXHSBatchIPRefsPerSlidePlanningAndDelivery(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, _, _ = setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)

	// Create a tiny valid PNG reference image on disk
	refBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	refPath := filepath.Join(t.TempDir(), "ip_avatar.png")
	if err := os.WriteFile(refPath, refBytes, 0o644); err != nil {
		t.Fatalf("write ref png: %v", err)
	}

	h := srv.Handler()
	// 1. Persona save/list persists ipDescription, ipRefMode, and refSpecs
	rrSave := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/personas", map[string]any{
		"name":          "吃播IP博主",
		"niche":         "吃播博主",
		"ipDescription": "圆框眼镜短发女孩，穿鹅黄色卫衣",
		"ipRefMode":     "auto",
		"refSpecs": []map[string]any{
			{"path": refPath, "label": "ip_avatar.png", "role": "角色长相"},
		},
	})
	if rrSave.Code != 200 {
		t.Fatalf("save persona with IP refs failed: %d %s", rrSave.Code, rrSave.Body.String())
	}
	var saved struct {
		Persona PersonaProfile `json:"persona"`
	}
	_ = json.Unmarshal(rrSave.Body.Bytes(), &saved)
	if saved.Persona.IPDescription != "圆框眼镜短发女孩，穿鹅黄色卫衣" || len(saved.Persona.RefSpecs) != 1 || saved.Persona.RefSpecs[0].Path != refPath {
		t.Fatalf("expected IP refs persisted on persona, got %+v", saved.Persona)
	}

	// 2. Verify applyIPRefModeToSlides across auto / cover_summary / all / none
	rawSlides := []BatchSlidePlan{
		{Index: 0, Role: "cover", Title: "封面", Theme: "封面", UseRef: boolPtr(true), RefReason: "封面IP出镜"},
		{Index: 1, Role: "body", Title: "对比表", Theme: "纯表格", UseRef: boolPtr(false), RefReason: "纯对比不带人"},
		{Index: 2, Role: "summary", Title: "总结", Theme: "总结", UseRef: boolPtr(true), RefReason: "结尾互动"},
	}
	autoRes := applyIPRefModeToSlides(append([]BatchSlidePlan(nil), rawSlides...), IPRefModeAuto, true)
	if !*autoRes[0].UseRef || *autoRes[1].UseRef || !*autoRes[2].UseRef {
		t.Fatalf("expected auto mode to preserve LLM useRef decisions [T,F,T], got %+v", autoRes)
	}
	allRes := applyIPRefModeToSlides(append([]BatchSlidePlan(nil), rawSlides...), IPRefModeAll, true)
	if !*allRes[0].UseRef || !*allRes[1].UseRef || !*allRes[2].UseRef {
		t.Fatalf("expected all mode [T,T,T], got %+v", allRes)
	}
	noneRes := applyIPRefModeToSlides(append([]BatchSlidePlan(nil), rawSlides...), IPRefModeNone, true)
	if *noneRes[0].UseRef || *noneRes[1].UseRef || *noneRes[2].UseRef {
		t.Fatalf("expected none mode [F,F,F], got %+v", noneRes)
	}

	// 3. Verify runTopicImages delivers IP ref ONLY to slides where UseRef==true (not slide 1!)
	sim := XHSBatchDoc{
		ID:            "xhsb_ip_per_slide",
		Title:         "吃播IP分镜测试",
		Status:        "paused",
		GateMode:      GateAuto,
		StyleStrategy: StyleStrategySingle,
		OnError:       OnErrorPause,
		Persona: PersonaProfile{
			Name:          "吃播IP博主",
			Niche:         "吃播博主",
			IPDescription: "圆框眼镜短发女孩，穿鹅黄色卫衣",
			IPRefMode:     IPRefModeAuto,
			RefSpecs:      []generateItemRef{{Path: refPath, Label: "ip_avatar.png", Role: "角色长相"}},
		},
		VisualConfig: BatchVisualConfig{
			ModelRef:   "mockxhs:img-1",
			Style1:     "FA-002",
			Resolution: "1k",
			Ratio:      "3:4",
			IPRefMode:  IPRefModeAuto,
		},
		CopyConfig: BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mockxhs:txt-1"},
		Items: []BatchTopicItem{
			{
				ID:            "tp_ip_1",
				Index:         0,
				Topic:         "深夜便利店关东煮测评",
				ImageCount:    3,
				Enabled:       true,
				Status:        "plan_ready",
				ResolvedStyle: "FA-002",
				PlanSlides:    rawSlides,
			},
		},
	}
	srv.xhsBatch().mu.Lock()
	if err := srv.xhsBatch().saveDocLocked(&sim); err != nil {
		srv.xhsBatch().mu.Unlock()
		t.Fatalf("saveDocLocked: %v", err)
	}
	srv.xhsBatch().mu.Unlock()

	rrResume := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+sim.ID+"/resume", nil)
	if rrResume.Code != 200 {
		t.Fatalf("resume failed: %d %s", rrResume.Code, rrResume.Body.String())
	}
	done := waitForBatchStatus(t, srv, sim.ID, "completed")
	imgs, err := srv.DB.Images(done.Items[0].RunID)
	if err != nil || len(imgs) != 3 {
		t.Fatalf("expected 3 generated images, got err=%v len=%d", err, len(imgs))
	}
	// Check stored per-slide refs in image Meta: slide 0 -> 1 ref, slide 1 -> 0 refs, slide 2 -> 1 ref
	refCountOf := func(rawMeta json.RawMessage) int {
		var meta struct {
			Refs     []string          `json:"refs"`
			RefSpecs []generateItemRef `json:"refSpecs"`
		}
		_ = json.Unmarshal(rawMeta, &meta)
		if len(meta.RefSpecs) > 0 {
			return len(meta.RefSpecs)
		}
		return len(meta.Refs)
	}
	c0, c1, c2 := refCountOf(imgs[0].Meta), refCountOf(imgs[1].Meta), refCountOf(imgs[2].Meta)
	if c0 != 1 || c1 != 0 || c2 != 1 {
		t.Fatalf("expected per-slide refs [1, 0, 1], got [%d, %d, %d] (metas=%s | %s | %s)", c0, c1, c2, string(imgs[0].Meta), string(imgs[1].Meta), string(imgs[2].Meta))
	}
	if !strings.Contains(imgs[0].Prompt, "参考图使用说明") || strings.Contains(imgs[1].Prompt, "参考图使用说明") || !strings.Contains(imgs[2].Prompt, "参考图使用说明") {
		t.Fatalf("expected ref directive only on slides 0 & 2, got prompts: [0]=%v [1]=%v [2]=%v",
			strings.Contains(imgs[0].Prompt, "参考图使用说明"),
			strings.Contains(imgs[1].Prompt, "参考图使用说明"),
			strings.Contains(imgs[2].Prompt, "参考图使用说明"))
	}
}

func TestXHSBatchResumeRefreshesUpdatedIPRefOnPartialRun(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, _, imgHits := setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)

	refBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	tmp := t.TempDir()
	oldRefPath := filepath.Join(tmp, "old_bad_ip.png")
	newRefPath := filepath.Join(tmp, "new_good_ip.png")
	if err := os.WriteFile(oldRefPath, refBytes, 0o644); err != nil {
		t.Fatalf("write old ref: %v", err)
	}
	if err := os.WriteFile(newRefPath, refBytes, 0o644); err != nil {
		t.Fatalf("write new ref: %v", err)
	}

	// Seed a partial run: slide 0 failed (old ref), slide 1 done (no ref), slide 2 failed (old ref).
	runID := "run_partial_ip_retry"
	donePath := filepath.Join(tmp, "02_done.png")
	_ = os.WriteFile(donePath, refBytes, 0o644)
	oldSpec0, _ := json.Marshal(map[string]any{
		"modelRef": "mockxhs:img-1",
		"prompt":   "封面画面\n\n【参考图使用说明（必须严格遵循所附参考图，优先级高于默认泛化想象）】\n- 参考图 1（角色长相）：旧形象说明",
		"ratio":    "3:4",
		"refs":     []string{oldRefPath},
	})
	doneSpec1, _ := json.Marshal(map[string]any{
		"modelRef": "mockxhs:img-1",
		"prompt":   "纯表格画面",
		"ratio":    "3:4",
	})
	oldSpec2, _ := json.Marshal(map[string]any{
		"modelRef": "mockxhs:img-1",
		"prompt":   "结尾画面\n\n【参考图使用说明（必须严格遵循所附参考图，优先级高于默认泛化想象）】\n- 参考图 1（角色长相）：旧形象说明",
		"ratio":    "3:4",
		"refs":     []string{oldRefPath},
	})
	if err := srv.DB.InsertRun(&store.Run{
		ID:     runID,
		Mode:   "canvas",
		Title:  "断点更换IP测试",
		Status: "partial",
		Dir:    tmp,
	}, []store.Image{
		{ID: "img_p_0", RunID: runID, Idx: 0, Status: "failed", Theme: "封面", Prompt: "封面画面", Error: "上游报错", Meta: oldSpec0},
		{ID: "img_p_1", RunID: runID, Idx: 1, Status: "done", Path: donePath, Thumb: donePath, Theme: "纯表格", Prompt: "纯表格画面", Meta: doneSpec1},
		{ID: "img_p_2", RunID: runID, Idx: 2, Status: "failed", Theme: "结尾", Prompt: "结尾画面", Error: "上游报错", Meta: oldSpec2},
	}); err != nil {
		t.Fatalf("InsertRun failed: %v", err)
	}

	sim := XHSBatchDoc{
		ID:            "xhsb_partial_ip_swap",
		Title:         "断点更换IP测试",
		Status:        "paused_error",
		PauseReason:   "上游报错",
		GateMode:      GateAuto,
		StyleStrategy: StyleStrategySingle,
		OnError:       OnErrorPause,
		Persona: PersonaProfile{
			Name:          "吃播IP博主",
			Niche:         "吃播博主",
			IPDescription: "旧形象说明",
			IPRefMode:     IPRefModeAuto,
			RefSpecs:      []generateItemRef{{Path: oldRefPath, Label: "old_bad_ip.png", Role: "角色长相"}},
		},
		VisualConfig: BatchVisualConfig{
			ModelRef:   "mockxhs:img-1",
			Style1:     "FA-002",
			Resolution: "1k",
			Ratio:      "3:4",
			IPRefMode:  IPRefModeAuto,
			Refs:       []string{oldRefPath},
			RefSpecs:   []generateItemRef{{Path: oldRefPath, Label: "old_bad_ip.png", Role: "角色长相"}},
		},
		CopyConfig: BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mockxhs:txt-1"},
		Items: []BatchTopicItem{
			{
				ID:            "tp_swap_1",
				Index:         0,
				Topic:         "深夜关东煮测评",
				ImageCount:    3,
				Enabled:       true,
				Status:        "partial",
				ResolvedStyle: "FA-002",
				RunID:         runID,
				PlanSlides: []BatchSlidePlan{
					{Index: 0, Role: "cover", Title: "封面", Theme: "封面", UseRef: boolPtr(true)},
					{Index: 1, Role: "body", Title: "对比表", Theme: "纯表格", UseRef: boolPtr(false)},
					{Index: 2, Role: "summary", Title: "结尾", Theme: "结尾", UseRef: boolPtr(true)},
				},
			},
		},
	}
	srv.xhsBatch().mu.Lock()
	if err := srv.xhsBatch().saveDocLocked(&sim); err != nil {
		srv.xhsBatch().mu.Unlock()
		t.Fatalf("saveDocLocked: %v", err)
	}
	srv.xhsBatch().mu.Unlock()

	h := srv.Handler()
	// User swaps IP reference image to new_good_ip.png and clicks resume
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+sim.ID+"/items", map[string]any{
		"persona": map[string]any{
			"name":          "吃播IP博主",
			"niche":         "吃播博主",
			"ipDescription": "全新红围巾元气短发女孩",
			"ipRefMode":     "auto",
			"refSpecs":      []map[string]any{{"path": newRefPath, "label": "new_good_ip.png", "role": "角色长相"}},
		},
		"visualConfig": map[string]any{
			"modelRef":   "mockxhs:img-1",
			"style1":     "FA-002",
			"resolution": "1k",
			"ratio":      "3:4",
			"ipRefMode":  "auto",
			"refs":       []string{newRefPath},
			"refSpecs":   []map[string]any{{"path": newRefPath, "label": "new_good_ip.png", "role": "角色长相"}},
		},
		"applyToFailed": true,
	})
	if rrPatch.Code != 200 {
		t.Fatalf("patch updated IP ref failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}

	rrResume := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+sim.ID+"/resume", nil)
	if rrResume.Code != 200 {
		t.Fatalf("resume failed: %d %s", rrResume.Code, rrResume.Body.String())
	}
	done := waitForBatchStatus(t, srv, sim.ID, "completed")
	if done.Items[0].RunID != runID {
		t.Fatalf("expected partial runID %s preserved, got %s", runID, done.Items[0].RunID)
	}
	if imgHits.Load() != 2 {
		t.Fatalf("expected only the 2 failed slides retried (done slide preserved), got imgHits=%d", imgHits.Load())
	}
	imgs, err := srv.DB.Images(runID)
	if err != nil || len(imgs) != 3 {
		t.Fatalf("expected 3 images in run, got err=%v len=%d", err, len(imgs))
	}
	for _, sIdx := range []int{0, 2} {
		var meta struct {
			Refs []string `json:"refs"`
		}
		_ = json.Unmarshal(imgs[sIdx].Meta, &meta)
		if len(meta.Refs) != 1 || !strings.EqualFold(filepath.Clean(meta.Refs[0]), filepath.Clean(newRefPath)) {
			t.Fatalf("slide %d expected updated IP ref %q, got %v", sIdx, newRefPath, meta.Refs)
		}
		if strings.Contains(imgs[sIdx].Prompt, "旧形象说明") || !strings.Contains(imgs[sIdx].Prompt, "全新红围巾元气短发女孩") {
			t.Fatalf("slide %d expected refreshed IP description in prompt, got %q", sIdx, imgs[sIdx].Prompt)
		}
	}
}

func TestXHSBatchPlanEachSwitchToAutoAndRedrawWithEditedCopy(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, _, imgHits := setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 25 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)

	h := srv.Handler()
	rrStart := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/start", map[string]any{
		"title":         "逐篇审分镜与重出图回归",
		"gateMode":      "plan_each",
		"styleStrategy": "single",
		"persona":       map[string]any{"name": "效率博主", "niche": "AI 工具", "defaultImageCount": 2},
		"visualConfig":  map[string]any{"modelRef": "mockxhs:img-1", "style1": "FA-001", "resolution": "1k", "ratio": "3:4"},
		"copyConfig":    map[string]any{"platform": "xiaohongshu", "modelRef": "mockxhs:txt-1"},
		"items": []map[string]any{
			{"id": "e1", "topic": "逐篇审校主题 1", "imageCount": 2, "enabled": true},
			{"id": "e2", "topic": "逐篇审校主题 2", "imageCount": 2, "enabled": true},
			{"id": "e3", "topic": "逐篇审校主题 3", "imageCount": 2, "enabled": true},
		},
	})
	if rrStart.Code != 200 {
		t.Fatalf("start plan_each failed: %d %s", rrStart.Code, rrStart.Body.String())
	}
	var startResp struct {
		Batch XHSBatchDoc `json:"batch"`
	}
	_ = json.Unmarshal(rrStart.Body.Bytes(), &startResp)
	batchID := startResp.Batch.ID

	// 1. Topic 1 plans and pauses BEFORE generating any images; Topics 2 & 3 stay pending.
	p1 := waitForBatchStatus(t, srv, batchID, "paused_plan_review")
	if imgHits.Load() != 0 {
		t.Fatalf("plan_each must not generate images before review, got %d", imgHits.Load())
	}
	if p1.Items[0].Status != "plan_ready" || p1.Items[1].Status != "pending" || p1.Items[2].Status != "pending" {
		t.Fatalf("unexpected statuses after topic 1 plan: %q %q %q", p1.Items[0].Status, p1.Items[1].Status, p1.Items[2].Status)
	}

	// 2. Edit Topic 1's multi-line long on-image copy via PATCH, then resume.
	longCopy := "第一行：主标题核心卖点\n第二行：痛点拆解与真实数据对比\n第三行：直接照抄的三步清单"
	p1.Items[0].PlanSlides[0].Text = longCopy
	rrPatch1 := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+batchID+"/items", map[string]any{
		"items": p1.Items,
	})
	if rrPatch1.Code != 200 {
		t.Fatalf("patch edited multi-line slide copy failed: %d %s", rrPatch1.Code, rrPatch1.Body.String())
	}
	rrRes1 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/resume", nil)
	if rrRes1.Code != 200 {
		t.Fatalf("resume after topic 1 review failed: %d %s", rrRes1.Code, rrRes1.Body.String())
	}

	// 3. Topic 1 completes (2 images), then Topic 2 plans and pauses again at paused_plan_review!
	p2 := waitForBatchStatus(t, srv, batchID, "paused_plan_review")
	if p2.Items[0].Status != "done" || p2.Items[1].Status != "plan_ready" || p2.Items[2].Status != "pending" {
		t.Fatalf("expected topic 0 done, topic 1 plan_ready, topic 2 pending; got %q %q %q", p2.Items[0].Status, p2.Items[1].Status, p2.Items[2].Status)
	}
	if p2.Items[0].PlanSlides[0].Text != longCopy {
		t.Fatalf("multi-line slide copy was altered: %q", p2.Items[0].PlanSlides[0].Text)
	}
	if imgHits.Load() != 2 {
		t.Fatalf("expected exactly 2 images generated after approving topic 1, got %d", imgHits.Load())
	}

	// 4. Switch gateMode from plan_each -> auto mid-batch and resume -> Topics 2 & 3 finish non-stop.
	rrSwitchAuto := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+batchID+"/items", map[string]any{
		"gateMode": "auto",
	})
	if rrSwitchAuto.Code != 200 {
		t.Fatalf("patch gateMode=auto failed: %d %s", rrSwitchAuto.Code, rrSwitchAuto.Body.String())
	}
	rrRes2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/resume", nil)
	if rrRes2.Code != 200 {
		t.Fatalf("resume in auto mode failed: %d %s", rrRes2.Code, rrRes2.Body.String())
	}
	done := waitForBatchStatus(t, srv, batchID, "completed")
	if imgHits.Load() != 6 || done.Items[1].Status != "done" || done.Items[2].Status != "done" {
		t.Fatalf("expected 6 total images and all completed, got imgs=%d statuses=%q/%q/%q", imgHits.Load(), done.Items[0].Status, done.Items[1].Status, done.Items[2].Status)
	}

	// 5. Edit a completed topic's slide copy and trigger stage="redraw" -> preserves edited slides and draws fresh images.
	oldRunID := done.Items[0].RunID
	updatedCopy := "全新修订文案第一行\n全新修订文案第二行"
	done.Items[0].PlanSlides[0].Text = updatedCopy
	rrPatchDone := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+batchID+"/items", map[string]any{
		"items": done.Items,
	})
	if rrPatchDone.Code != 200 {
		t.Fatalf("patch completed topic slides failed: %d %s", rrPatchDone.Code, rrPatchDone.Body.String())
	}
	rrRedraw := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/items/e1/retry", map[string]any{
		"stage": "redraw",
	})
	if rrRedraw.Code != 200 {
		t.Fatalf("retry stage=redraw failed: %d %s", rrRedraw.Code, rrRedraw.Body.String())
	}
	afterRedraw := waitForBatchStatus(t, srv, batchID, "completed")
	if afterRedraw.Items[0].PlanSlides[0].Text != updatedCopy {
		t.Fatalf("redraw must preserve edited slide copy, got %q", afterRedraw.Items[0].PlanSlides[0].Text)
	}
	if afterRedraw.Items[0].RunID == "" || afterRedraw.Items[0].RunID == oldRunID {
		t.Fatalf("redraw must generate a fresh runID (old=%s new=%s)", oldRunID, afterRedraw.Items[0].RunID)
	}
	if imgHits.Load() != 8 {
		t.Fatalf("expected 8 total images after redrawing 2-slide topic, got %d", imgHits.Load())
	}
}

func TestXHSBatchUnifiedThemeCoverMarkerAndSingleSlideOrTopicRun(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, _, imgHits := setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 25 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)

	h := srv.Handler()
	rrStart := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/start", map[string]any{
		"title":         "统一主题与单张单篇出图测试",
		"gateMode":      "plan_each",
		"styleStrategy": "single",
		"persona":       map[string]any{"name": "效率博主", "niche": "AI 工作流", "defaultImageCount": 3},
		"visualConfig":  map[string]any{"modelRef": "mockxhs:img-1", "style1": "FA-001", "resolution": "1k", "ratio": "3:4"},
		"copyConfig":    map[string]any{"platform": "xiaohongshu", "modelRef": "mockxhs:txt-1"},
		"items": []map[string]any{
			{"id": "u1", "topic": "手冲咖啡新手 5 大避坑指南", "imageCount": 3, "enabled": true},
			{"id": "u2", "topic": "一人公司提效清单", "imageCount": 2, "enabled": true},
		},
	})
	if rrStart.Code != 200 {
		t.Fatalf("start batch failed: %d %s", rrStart.Code, rrStart.Body.String())
	}
	var startResp struct {
		Batch XHSBatchDoc `json:"batch"`
	}
	_ = json.Unmarshal(rrStart.Body.Bytes(), &startResp)
	batchID := startResp.Batch.ID

	// 1. Topic 1 plans and pauses. Planned slides must have unified Theme and empty Text.
	p1 := waitForBatchStatus(t, srv, batchID, "paused_plan_review")
	if len(p1.Items[0].PlanSlides) != 3 {
		t.Fatalf("expected 3 planned slides, got %d", len(p1.Items[0].PlanSlides))
	}
	for sIdx, sl := range p1.Items[0].PlanSlides {
		if strings.TrimSpace(sl.Theme) == "" {
			t.Fatalf("slide %d has empty Theme", sIdx)
		}
		if sl.Text != "" {
			t.Fatalf("slide %d expected unified Theme with empty Text, got Text=%q", sIdx, sl.Text)
		}
	}

	// 2. Edit slide 0 (cover, without writing "小红书封面") and slide 1 (body).
	p1.Items[0].PlanSlides[0].Role = "cover"
	p1.Items[0].PlanSlides[0].Theme = "手冲咖啡新手 5 大避坑｜照着做不再又苦又涩"
	p1.Items[0].PlanSlides[0].Text = ""
	p1.Items[0].PlanSlides[1].Role = "body"
	p1.Items[0].PlanSlides[1].Theme = "避坑一：水温别超 92 度，深烘豆 88 度最稳"
	p1.Items[0].PlanSlides[1].Text = ""
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+batchID+"/items", map[string]any{
		"items": p1.Items,
	})
	if rrPatch.Code != 200 {
		t.Fatalf("patch unified slides failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}

	// 3. Single-slide generate on P1 cover ONLY -> 1 image generated, prompt stays pure narrative
	// without injecting "小红书封面图" prefix or duplicate "文字要求：" (#599).
	rrSlide0 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/items/u1/slides/0/generate", map[string]any{})
	if rrSlide0.Code != 200 {
		t.Fatalf("single slide generate failed: %d %s", rrSlide0.Code, rrSlide0.Body.String())
	}
	var slide0Resp struct {
		Image store.Image `json:"image"`
	}
	_ = json.Unmarshal(rrSlide0.Body.Bytes(), &slide0Resp)
	if slide0Resp.Image.ID == "" {
		t.Fatalf("single slide generate returned empty image ID")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		im, err := srv.DB.GetImage(slide0Resp.Image.ID)
		if err == nil && im.Status == "done" {
			if strings.Contains(im.Prompt, "小红书封面图") {
				t.Fatalf("cover slide prompt must stay pure narrative without 小红书封面图 prefix (#599), got %q", im.Prompt)
			}
			if strings.Contains(im.Prompt, "文字要求：") {
				t.Fatalf("unified theme prompt must not append duplicate 文字要求, got %q", im.Prompt)
			}
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if imgHits.Load() != 1 {
		t.Fatalf("expected exactly 1 image after single-slide generate, got %d", imgHits.Load())
	}

	// 4. Single-topic run on u1 -> MUST skip already-done P1 and only generate P2 & P3 (2 new hits -> total 3),
	// assemble all 3 images in order, and pause WITHOUT auto-running u2!
	rrRunTopic := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/items/u1/run", map[string]any{
		"redraw": false,
	})
	if rrRunTopic.Code != 200 {
		t.Fatalf("run single topic failed: %d %s", rrRunTopic.Code, rrRunTopic.Body.String())
	}
	afterSingleTopic := waitForBatchStatus(t, srv, batchID, "paused_plan_review", "paused")
	if afterSingleTopic.Items[0].Status != "done" || afterSingleTopic.Items[0].PostID == "" {
		t.Fatalf("expected u1 done with postId, got status=%q postId=%q", afterSingleTopic.Items[0].Status, afterSingleTopic.Items[0].PostID)
	}
	if afterSingleTopic.Items[1].Status != "pending" {
		t.Fatalf("single-topic run must not auto-run u2, got u2 status=%q", afterSingleTopic.Items[1].Status)
	}
	if imgHits.Load() != 3 {
		t.Fatalf("single-topic run must skip already-done P1 (expected 3 total image hits, got %d)", imgHits.Load())
	}
	_, postData, pErr := srv.loadPost(afterSingleTopic.Items[0].PostID)
	if pErr != nil || len(postData.Images) != 3 {
		t.Fatalf("expected assembled post with 3 ordered images, err=%v len=%d", pErr, len(postData.Images))
	}
	if postData.Images[0].ImageID != slide0Resp.Image.ID {
		t.Fatalf("expected assembled post cover to reuse P1 single-generated image %s, got %s", slide0Resp.Image.ID, postData.Images[0].ImageID)
	}
	// Body slide P2 must NOT be labeled as 小红书封面图, and MUST carry hidden
	// Xiaohongshu card-position + overall topic context without polluting sl.Theme (#315).
	p2Im, err := srv.DB.GetImage(postData.Images[1].ImageID)
	if err != nil {
		t.Fatalf("load P2 image: %v", err)
	}
	if p2Im.Idx != 1 || filepath.Base(p2Im.Path) != "02.png" {
		t.Fatalf("incremental P2 must preserve slot index 1 (02.png), got idx=%d path=%q", p2Im.Idx, p2Im.Path)
	}
	if strings.Contains(p2Im.Prompt, "小红书封面图") {
		t.Fatalf("body slide must not be prefixed with 小红书封面图, got %q", p2Im.Prompt)
	}
	for _, want := range []string{
		"避坑一：水温别超 92 度，深烘豆 88 度最稳",
		"小红书图文笔记的第 2/3 张内页卡片",
		"所属整篇主题是：手冲咖啡新手 5 大避坑指南",
		"严禁将括号内任何文字绘制或显示在图片上",
	} {
		if !strings.Contains(p2Im.Prompt, want) {
			t.Fatalf("body slide P2 prompt missing %q, got %q", want, p2Im.Prompt)
		}
	}
	if strings.Contains(afterSingleTopic.Items[0].PlanSlides[1].Theme, xhsHiddenCardContextMarker) {
		t.Fatalf("persisted slide Theme must stay clean without hidden context, got %q", afterSingleTopic.Items[0].PlanSlides[1].Theme)
	}
	p3Im, err := srv.DB.GetImage(postData.Images[2].ImageID)
	if err != nil {
		t.Fatalf("load P3 image: %v", err)
	}
	if p3Im.Idx != 2 || filepath.Base(p3Im.Path) != "03.png" {
		t.Fatalf("incremental P3 must preserve slot index 2 (03.png), got idx=%d path=%q", p3Im.Idx, p3Im.Path)
	}
	for _, want := range []string{
		"小红书图文笔记的第 3/3 张结尾总结卡片",
		"所属整篇主题是：手冲咖啡新手 5 大避坑指南",
		"严禁将括号内任何文字绘制或显示在图片上",
	} {
		if !strings.Contains(p3Im.Prompt, want) {
			t.Fatalf("summary slide P3 prompt missing %q, got %q", want, p3Im.Prompt)
		}
	}

	// 5. Single-topic plan on u2 -> plans u2 slides without generating any new images.
	rrPlanU2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/items/u2/plan", map[string]any{})
	if rrPlanU2.Code != 200 {
		t.Fatalf("plan single topic u2 failed: %d %s", rrPlanU2.Code, rrPlanU2.Body.String())
	}
	if imgHits.Load() != 3 {
		t.Fatalf("plan single topic must not generate images, got %d hits", imgHits.Load())
	}
	rrGet := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/batch/"+batchID, nil)
	if rrGet.Code != 200 {
		t.Fatalf("get batch detail failed: %d %s", rrGet.Code, rrGet.Body.String())
	}
	var detailResp struct {
		Batch  XHSBatchDoc            `json:"batch"`
		Images map[string]store.Image `json:"images"`
	}
	_ = json.Unmarshal(rrGet.Body.Bytes(), &detailResp)
	if detailResp.Batch.Items[1].Status != "plan_ready" || len(detailResp.Batch.Items[1].PlanSlides) != 2 {
		t.Fatalf("expected u2 plan_ready with 2 slides, got status=%q slides=%d", detailResp.Batch.Items[1].Status, len(detailResp.Batch.Items[1].PlanSlides))
	}
	if _, ok := detailResp.Images[slide0Resp.Image.ID]; !ok {
		t.Fatalf("GET /api/canvas/batch/{id} must include single-slide generated image %s in images map", slide0Resp.Image.ID)
	}
}

func TestEffectiveSlideThemeForGeneration(t *testing.T) {
	topic := "手冲咖啡新手 5 大避坑指南"

	// 1. Cover slide stays pure narrative without injecting 小红书封面图 prefix or inner-card context (#599).
	cover := effectiveSlideThemeForGeneration(BatchSlidePlan{Role: "cover", Theme: "新手手冲不再又苦又涩"}, 0, 6, topic, WorkflowKindXHSBatch)
	if cover != "新手手冲不再又苦又涩" {
		t.Fatalf("unexpected cover theme: %q", cover)
	}
	// Strips accidental LLM cover prefix too (#599).
	coverStripped := effectiveSlideThemeForGeneration(BatchSlidePlan{Role: "cover", Theme: "小红书封面图：新手手冲不再又苦又涩"}, 0, 6, topic, WorkflowKindXHSBatch)
	if coverStripped != "新手手冲不再又苦又涩" {
		t.Fatalf("expected cover prefix stripped, got %q", coverStripped)
	}

	// 2. Body slide puts own content first, then fenced non-displayed Xiaohongshu card + topic context.
	body := effectiveSlideThemeForGeneration(BatchSlidePlan{Role: "body", Theme: "水温控制在 90-92 度"}, 1, 6, topic, WorkflowKindXHSBatch)
	if !strings.HasPrefix(body, "水温控制在 90-92 度\n（") {
		t.Fatalf("body theme must start with slide content before hidden context, got %q", body)
	}
	for _, want := range []string{
		"小红书图文笔记的第 2/6 张内页卡片",
		"所属整篇主题是：手冲咖啡新手 5 大避坑指南",
		"严禁将括号内任何文字绘制或显示在图片上",
		"切勿将平台名、页码卡片身份、总主题标注或本段说明画进图片",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body theme missing %q: %q", want, body)
		}
	}

	// 3. Summary slide identifies itself as 结尾总结卡片.
	summary := effectiveSlideThemeForGeneration(BatchSlidePlan{Role: "summary", Theme: "收藏照着冲，评论区交作业"}, 5, 6, topic, WorkflowKindXHSBatch)
	if !strings.Contains(summary, "小红书图文笔记的第 6/6 张结尾总结卡片") || !strings.Contains(summary, "所属整篇主题是："+topic) {
		t.Fatalf("summary theme missing role/topic context: %q", summary)
	}

	// 4. Idempotency: calling again on already-annotated string must not duplicate.
	again := effectiveSlideThemeForGeneration(BatchSlidePlan{Role: "body", Theme: body}, 1, 6, topic, WorkflowKindXHSBatch)
	if again != body {
		t.Fatalf("expected idempotent result, got %q", again)
	}

	// 5. Empty topic still injects card position cleanly without trailing colon.
	noTopic := effectiveSlideThemeForGeneration(BatchSlidePlan{Role: "body", Theme: "第二步：闷蒸 30 秒"}, 1, 4, "", WorkflowKindXHSBatch)
	if !strings.Contains(noTopic, "小红书图文笔记的第 2/4 张内页卡片") || strings.Contains(noTopic, "所属整篇主题是：") {
		t.Fatalf("unexpected no-topic theme: %q", noTopic)
	}

	// 6. Novel promo non-cover slides are untouched.
	novelBody := effectiveSlideThemeForGeneration(BatchSlidePlan{Role: "body", Theme: "女主推开石门"}, 1, 6, "古风悬疑", WorkflowKindNovelPromo)
	if novelBody != "女主推开石门" {
		t.Fatalf("novel promo body slide should remain untouched, got %q", novelBody)
	}

	// 7. Empty slide theme stays empty.
	if got := effectiveSlideThemeForGeneration(BatchSlidePlan{Role: "body"}, 1, 6, topic, WorkflowKindXHSBatch); got != "" {
		t.Fatalf("empty slide theme must remain empty, got %q", got)
	}
}

func makeSolidPNGBytes(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return buf.Bytes()
}

// #332: Regenerating a failed middle slide (e.g. P3 / slideIdx=2) must write to
// 03.png (never overwriting P1's 01.png or the episode's primary run.json), and
// redrawing P3 in place must immediately invalidate /files/local preview ETag/cache.
func TestSingleSlideRegeneratePreservesSlotIndexAndPreviewCache(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	var imgSeq atomic.Int32
	palette := []color.RGBA{
		{R: 20, G: 200, B: 60, A: 255},  // 1st single-slide regen of P3: green
		{R: 30, G: 90, B: 245, A: 255},  // 2nd single-slide redraw of P3: blue
	}
	var promptMu sync.Mutex
	var capturedPrompts []string
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/images/generations") {
			var body struct {
				Prompt string `json:"prompt"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			promptMu.Lock()
			capturedPrompts = append(capturedPrompts, body.Prompt)
			promptMu.Unlock()
			n := int(imgSeq.Add(1)) - 1
			col := palette[n%len(palette)]
			pngBytes := makeSolidPNGBytes(t, 64, 64, col)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(pngBytes)}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(mockAPI.Close)

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockslot",
			Name:    "MockSlot",
			Kind:    "openai",
			Purpose: "image",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "img-slot", Label: "Img Slot", Kind: "image"}},
		})
		return nil
	})
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}
	_ = secrets.Set("provider:mockslot", "sk-slot-key")

	srv.xhsBatch().pollInterval = 25 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)

	batchDoc := XHSBatchDoc{
		ID:            "xhsb_slot_332",
		WorkflowKind:  WorkflowKindNovelPromo,
		Title:         "炼骨崖测试画布",
		Status:        "paused_error",
		GateMode:      GatePlanFirst,
		StyleStrategy: StyleStrategySingle,
		OnError:       OnErrorPause,
		VisualConfig: BatchVisualConfig{
			ModelRef:   "mockslot:img-slot",
			Style1:     "FA-001",
			Resolution: "1k",
			Ratio:      "3:4",
		},
		Items: []BatchTopicItem{
			{
				ID:           "ep1",
				Index:        0,
				Topic:        "山脚集合立军令状",
				ImageCount:   4,
				Enabled:      true,
				Status:       "done",
				PlanApproved: true,
			},
			{
				ID:            "ep2",
				Index:         1,
				Topic:         "爬炼骨崖半空手滑",
				ImageCount:    4,
				Enabled:       true,
				Status:        "partial",
				PlanApproved:  true,
				ResolvedStyle: "FA-001",
				RunID:         "run_ep2_primary",
				PlanSlides: []BatchSlidePlan{
					{Index: 0, Role: "cover", VisualKind: "cover", Layout: "SC-001", Title: "P1封面", Theme: "P1悬念封面：正午惨白岩壁"},
					{Index: 1, Role: "body", VisualKind: "comic_panel", Layout: "SC-001", Title: "P2铺垫", Theme: "P2画面：山脚抬头仰望陡坡"},
					{Index: 2, Role: "body", VisualKind: "comic_panel", Layout: "SC-001", Title: "P3手滑", Theme: "P3特写：扶着竹竿一步一挪腿像灌铅"},
					{Index: 3, Role: "summary", VisualKind: "cliffhanger", Layout: "SC-001", Title: "P4断章", Theme: "P4结尾钩子：崖顶朝下比小拇指"},
				},
			},
		},
	}

	// Seed Episode 2's output folder and primary 4-slide run (P1/P2/P4 done, P3 failed).
	topicSub := sanitizeName(firstNRunes(batchDoc.Items[1].Topic, 22))
	epDir := filepath.Join(settings.Get().WorksDir, filepath.FromSlash(batchOutputRelDir(&batchDoc)), "02_"+topicSub)
	if err := os.MkdirAll(filepath.Join(epDir, ".thumbs"), 0o755); err != nil {
		t.Fatalf("mkdir epDir: %v", err)
	}
	p1OrigBytes := makeSolidPNGBytes(t, 64, 64, color.RGBA{R: 230, G: 40, B: 40, A: 255}) // red P1
	p2OrigBytes := makeSolidPNGBytes(t, 64, 64, color.RGBA{R: 220, G: 180, B: 30, A: 255})
	p4OrigBytes := makeSolidPNGBytes(t, 64, 64, color.RGBA{R: 150, G: 50, B: 210, A: 255})
	p1Path := filepath.Join(epDir, "01.png")
	p1Thumb := filepath.Join(epDir, ".thumbs", "01.jpg")
	p2Path := filepath.Join(epDir, "02.png")
	p4Path := filepath.Join(epDir, "04.png")
	for p, b := range map[string][]byte{p1Path: p1OrigBytes, p1Thumb: p1OrigBytes, p2Path: p2OrigBytes, p4Path: p4OrigBytes} {
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatalf("seed %s: %v", p, err)
		}
	}
	if err := srv.DB.InsertRun(&store.Run{
		ID:     "run_ep2_primary",
		Mode:   "canvas",
		Title:  "爬炼骨崖半空手滑",
		Status: "partial",
		Dir:    epDir,
	}, []store.Image{
		{ID: "img_ep2_0", RunID: "run_ep2_primary", Idx: 0, Status: "done", Path: p1Path, Thumb: p1Thumb, Theme: "P1"},
		{ID: "img_ep2_1", RunID: "run_ep2_primary", Idx: 1, Status: "done", Path: p2Path, Thumb: p2Path, Theme: "P2"},
		{ID: "img_ep2_2", RunID: "run_ep2_primary", Idx: 2, Status: "failed", Theme: "P3", Error: "upstream timeout"},
		{ID: "img_ep2_3", RunID: "run_ep2_primary", Idx: 3, Status: "done", Path: p4Path, Thumb: p4Path, Theme: "P4"},
	}); err != nil {
		t.Fatalf("InsertRun primary: %v", err)
	}
	if err := jobs.WriteRunJSON(srv.DB, "run_ep2_primary"); err != nil {
		t.Fatalf("WriteRunJSON primary: %v", err)
	}
	primaryRunJSONBefore, err := os.ReadFile(filepath.Join(epDir, "run.json"))
	if err != nil {
		t.Fatalf("read primary run.json: %v", err)
	}

	srv.xhsBatch().mu.Lock()
	if err := srv.xhsBatch().saveDocLocked(&batchDoc); err != nil {
		srv.xhsBatch().mu.Unlock()
		t.Fatalf("saveDocLocked: %v", err)
	}
	srv.xhsBatch().mu.Unlock()

	// Warm /files/local for P1 (unversioned URL must use no-cache + ETag, NOT immutable).
	rrP1 := doReq(t, h, srv.Token, http.MethodGet, "/files/local?p="+url.QueryEscape(p1Path)+"&w=480", nil)
	if rrP1.Code != 200 {
		t.Fatalf("GET P1 preview failed: %d", rrP1.Code)
	}
	if strings.Contains(rrP1.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("unversioned /files/local must not be immutable, got %q", rrP1.Header().Get("Cache-Control"))
	}
	p1ETag := rrP1.Header().Get("ETag")
	if p1ETag == "" {
		t.Fatalf("expected ETag on /files/local preview")
	}

	// 1. Single-slide regenerate P3 (slideIdx = 2).
	rrGen1 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchDoc.ID+"/items/ep2/slides/2/generate", map[string]any{})
	if rrGen1.Code != 200 {
		t.Fatalf("single-slide generate P3 failed: %d %s", rrGen1.Code, rrGen1.Body.String())
	}
	var gen1 struct {
		Run   store.Run   `json:"run"`
		Image store.Image `json:"image"`
	}
	_ = json.Unmarshal(rrGen1.Body.Bytes(), &gen1)
	if gen1.Image.Idx != 2 {
		t.Fatalf("expected single-slide P3 image Idx=2, got %d", gen1.Image.Idx)
	}

	var p3Done1 store.Image
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		im, gErr := srv.DB.GetImage(gen1.Image.ID)
		if gErr == nil && im.Status == "done" {
			p3Done1 = im
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if p3Done1.Status != "done" {
		t.Fatalf("P3 first regen did not finish in time: %+v", p3Done1)
	}
	if filepath.Dir(p3Done1.Path) != epDir || filepath.Base(p3Done1.Path) != "03.png" {
		t.Fatalf("expected P3 regen to write %s/03.png, got %q", epDir, p3Done1.Path)
	}
	promptMu.Lock()
	gotPrompts := append([]string(nil), capturedPrompts...)
	promptMu.Unlock()
	if len(gotPrompts) == 0 || !strings.Contains(gotPrompts[0], "扶着竹竿一步一挪") || strings.Contains(gotPrompts[0], "正午惨白岩壁") {
		t.Fatalf("expected P3 prompt (not P1), got %v", gotPrompts)
	}

	// P1's 01.png and primary run.json must remain 100% untouched!
	gotP1After, err := os.ReadFile(p1Path)
	if err != nil || !bytes.Equal(gotP1After, p1OrigBytes) {
		t.Fatalf("P1 01.png was corrupted/overwritten by P3 single-slide regeneration!")
	}
	primaryRunJSONAfter, err := os.ReadFile(filepath.Join(epDir, "run.json"))
	if err != nil || !bytes.Equal(primaryRunJSONAfter, primaryRunJSONBefore) {
		t.Fatalf("primary episode run.json was clobbered by single-slide sub-run!")
	}
	if _, err := os.Stat(filepath.Join(epDir, ".meta", gen1.Run.ID+".json")); err != nil {
		t.Fatalf("expected sub-run metadata tucked in .meta/%s.json: %v", gen1.Run.ID, err)
	}

	// Fetch P3 preview #1 (green) and verify ETag + versioned immutable behavior.
	p3PreviewURL := "/files/local?p=" + url.QueryEscape(p3Done1.Thumb) + "&w=480"
	rrPrev1 := doReq(t, h, srv.Token, http.MethodGet, p3PreviewURL, nil)
	if rrPrev1.Code != 200 {
		t.Fatalf("GET P3 preview #1 failed: %d", rrPrev1.Code)
	}
	etag1 := rrPrev1.Header().Get("ETag")
	body1 := append([]byte(nil), rrPrev1.Body.Bytes()...)

	// Conditional request with matching ETag returns 304 Not Modified.
	req304 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8787"+p3PreviewURL, nil)
	req304.Host = "127.0.0.1:8787"
	req304.Header.Set("X-Handraw-Token", srv.Token)
	req304.Header.Set("If-None-Match", etag1)
	rr304 := httptest.NewRecorder()
	h.ServeHTTP(rr304, req304)
	if rr304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified for unchanged preview, got %d", rr304.Code)
	}

	// Versioned URL (?v=...) gets immutable Cache-Control.
	rrVer := doReq(t, h, srv.Token, http.MethodGet, p3PreviewURL+"&v="+p3Done1.SHA256[:12], nil)
	if rrVer.Code != 200 || !strings.Contains(rrVer.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("versioned /files/local should return immutable Cache-Control, got code=%d cc=%q", rrVer.Code, rrVer.Header().Get("Cache-Control"))
	}

	// 2. Redraw P3 in place a second time (blue) -> overwrites 03.png / .thumbs/03.jpg.
	rrGen2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchDoc.ID+"/items/ep2/slides/2/generate", map[string]any{})
	if rrGen2.Code != 200 {
		t.Fatalf("second single-slide redraw P3 failed: %d %s", rrGen2.Code, rrGen2.Body.String())
	}
	var gen2 struct {
		Image store.Image `json:"image"`
	}
	_ = json.Unmarshal(rrGen2.Body.Bytes(), &gen2)
	var p3Done2 store.Image
	deadline2 := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline2) {
		im, gErr := srv.DB.GetImage(gen2.Image.ID)
		if gErr == nil && im.Status == "done" {
			p3Done2 = im
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if p3Done2.Status != "done" || p3Done2.Thumb != p3Done1.Thumb {
		t.Fatalf("expected P3 second redraw to overwrite same slot thumb %q, got %+v", p3Done1.Thumb, p3Done2)
	}

	// Re-fetching unversioned preview with stale If-None-Match MUST return 200 OK with NEW bytes!
	reqFresh := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8787"+p3PreviewURL, nil)
	reqFresh.Host = "127.0.0.1:8787"
	reqFresh.Header.Set("X-Handraw-Token", srv.Token)
	reqFresh.Header.Set("If-None-Match", etag1)
	rrFresh := httptest.NewRecorder()
	h.ServeHTTP(rrFresh, reqFresh)
	if rrFresh.Code != http.StatusOK {
		t.Fatalf("expected 200 OK after in-place redraw overwrite, got %d", rrFresh.Code)
	}
	if rrFresh.Header().Get("ETag") == etag1 {
		t.Fatalf("expected updated ETag after redraw overwrite, still %q", etag1)
	}
	if bytes.Equal(rrFresh.Body.Bytes(), body1) {
		t.Fatalf("expected fresh preview JPEG bytes after P3 redraw overwrite, got identical stale bytes")
	}
}

// #333: Single-slide re-planning must pass neighboring P_{k-1}/P_k/P_{k+1} context
// and optional director instructions, sanitize hybrid_promo immersion & canonical
// Bible asset bindings, honor keepLayout, and leave all other slides & images untouched.
func TestPlanSingleSlidePreservesNeighborsAndAppliesContextAndDirectorInstruction(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	// Seed layouts so hybrid_promo layout resolution recognizes SB-002 / SB-006 / SC-001 / IG-004.
	layoutsJSON := `[
		{"id":"SC-001","nameZh":"大标题封面卡"},
		{"id":"SB-002","nameZh":"四格起承转合"},
		{"id":"SB-006","nameZh":"中央大格爆发"},
		{"id":"SC-014","nameZh":"留白悬念收尾卡"},
		{"id":"IG-004","nameZh":"双栏对照表"}
	]`
	_ = os.WriteFile(filepath.Join(srv.PackDir, "references", "layouts.json"), []byte(layoutsJSON), 0o644)
	if loadedPack, lErr := resources.Load(srv.PackDir); lErr == nil {
		resources.SetCurrent(loadedPack)
	}

	var mu sync.Mutex
	var capturedUserMsgs []string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			userMsg := ""
			sysMsg := ""
			for _, m := range req.Messages {
				if m.Role == "system" {
					sysMsg = m.Content
				} else if m.Role == "user" {
					userMsg = m.Content
				}
			}
			mu.Lock()
			capturedUserMsgs = append(capturedUserMsgs, userMsg)
			mu.Unlock()

			reply := ""
			if strings.Contains(sysMsg, "小说漫画推文分镜导演") {
				// Deliberately test sanitizer & hybrid_promo explainer-layout guard too!
				reply = `{"slide":{"role":"body","visualKind":"clue_infographic","layout":"IG-004","title":"柴房对峙","theme":"四格起承转合：一、周管家踹开木门；二、我把碎银按在草席下，抬头直视他：「银子在这，你敢拿吗？」","characterIds":["陈渊","char_2"],"characterLooks":{"char_1":"look_damaged"},"propIds":["碎银"],"sceneId":"柴房"}}`
			} else {
				reply = `{"slide":{"role":"body","title":"90度黄金水温","theme":"深烘豆用 88 度、浅烘豆用 92 度，手摸壶壁微烫不灼手刚刚好","useRef":true,"refReason":"测试策略覆盖"}}`
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"content": reply}},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(mockLLM.Close)

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockreplan",
			Name:    "MockReplan",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "txt-replan", Label: "Txt Replan", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}
	_ = secrets.Set("provider:mockreplan", "sk-replan-key")

	// Part A: Novel Promo single-slide re-plan on P2 (slideIndex = 1)
	novelDoc := XHSBatchDoc{
		ID:             "xhsb_replan_novel_333",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyHybridPromo,
		Title:          "风雪柴房测试",
		Status:         "paused_plan_review",
		GateMode:       GatePlanFirst,
		VisualConfig:   BatchVisualConfig{Style1: "FA-001", Ratio: "3:4"},
		CopyConfig:     BatchCopyConfig{ModelRef: "mockreplan:txt-replan"},
		NovelBible: &NovelBible{
			Title:        "残银录",
			Genre:        "古风权谋",
			NarrativePOV: "first_person",
			Characters: []NovelCharacter{
				{
					ID: "char_1", Name: "陈渊", RoleTag: "第一人称主角", Appearance: "少年灰衣",
					ActiveLookID: "look_default",
					Looks: []NovelCharacterLook{
						{ID: "look_default", Label: "日常灰衣", Appearance: "少年灰衣"},
						{ID: "look_damaged", Label: "风雪战损", Appearance: "衣襟染霜破损"},
					},
				},
				{ID: "char_2", Name: "周管家", RoleTag: "反派管事", Appearance: "锦袍山羊胡"},
			},
			Props:  []NovelProp{{ID: "prop_1", Name: "碎银", Description: "带官印残痕的碎银"}},
			Scenes: []NovelScene{{ID: "scene_1", Name: "柴房", Description: "漏风破旧柴房"}},
		},
		Items: []BatchTopicItem{
			{
				ID:           "ep1",
				Index:        0,
				Topic:        "周管家深夜搜柴房",
				ImageCount:   4,
				Enabled:      true,
				Status:       "partial",
				PlanApproved: true,
				PlanSlides: []BatchSlidePlan{
					{Index: 0, Role: "cover", VisualKind: "cover", Layout: "SC-001", Title: "P1封面", Theme: "P1开场：风雪夜柴房门栓被铁靴踹裂", ImageID: "img_p1"},
					{Index: 1, Role: "body", VisualKind: "quote_card", Layout: "SB-002", Title: "P2旧版说教", Theme: "P2旧版：这里介绍陈府三房的势力结构与银两制度", ImageID: "img_existing_p2", ImageRunID: "run_existing_p2"},
					{Index: 2, Role: "body", VisualKind: "comic_panel", Layout: "SB-006", Title: "P3逼问", Theme: "P3承接：周管家举着灯笼逼近草席半步", ImageID: "img_p3"},
					{Index: 3, Role: "summary", VisualKind: "cliffhanger", Layout: "SC-014", Title: "P4断章", Theme: "P4结尾：碎银底部的官印露出一角", ImageID: "img_p4"},
				},
			},
		},
	}
	srv.xhsBatch().mu.Lock()
	if err := srv.xhsBatch().saveDocLocked(&novelDoc); err != nil {
		srv.xhsBatch().mu.Unlock()
		t.Fatalf("saveDocLocked novel: %v", err)
	}
	srv.xhsBatch().mu.Unlock()

	// 1. Re-plan P2 with director instruction (keepLayout=false -> replaces IG-004 with safe comic layout).
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+novelDoc.ID+"/items/ep1/slides/1/plan", map[string]any{
		"instruction": "去掉势力讲解，改成周管家踹门进屋、我把碎银藏进草席并正面顶回去的对手戏",
		"keepLayout":  false,
		"keepRole":    true,
	})
	if rr1.Code != 200 {
		t.Fatalf("single-slide plan P2 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var resp1 struct {
		Batch      XHSBatchDoc    `json:"batch"`
		Slide      BatchSlidePlan `json:"slide"`
		SlideIndex int            `json:"slideIndex"`
	}
	_ = json.Unmarshal(rr1.Body.Bytes(), &resp1)
	if resp1.SlideIndex != 1 {
		t.Fatalf("expected slideIndex=1, got %d", resp1.SlideIndex)
	}
	mu.Lock()
	uMsg1 := capturedUserMsgs[len(capturedUserMsgs)-1]
	mu.Unlock()
	for _, want := range []string{
		"P1（紧邻上一镜",
		"P2（当前待重规划目标镜",
		"P3（紧邻下一镜",
		"去掉势力讲解，改成周管家踹门进屋",
		"人物 char_1：陈渊",
	} {
		if !strings.Contains(uMsg1, want) {
			t.Fatalf("LLM user prompt missing context %q:\n%s", want, uMsg1)
		}
	}
	// Verify hybrid_promo sanitizer stripped "四格起承转合：" and "一、/二、", blocked IG-004, canonicalized IDs & look, and kept ImageID!
	gotP2 := resp1.Batch.Items[0].PlanSlides[1]
	if strings.HasPrefix(gotP2.Layout, "IG-") || gotP2.VisualKind == "clue_infographic" {
		t.Fatalf("hybrid_promo single-slide replan must block explainer layout/kind, got layout=%q kind=%q", gotP2.Layout, gotP2.VisualKind)
	}
	if strings.Contains(gotP2.Theme, "四格起承转合") || strings.Contains(gotP2.Theme, "一、") {
		t.Fatalf("expected theme sanitized of layout label and Chinese numbering, got %q", gotP2.Theme)
	}
	if len(gotP2.CharacterIDs) != 2 || gotP2.CharacterIDs[0] != "char_1" || gotP2.CharacterLooks["char_1"] != "look_damaged" {
		t.Fatalf("expected canonical characterIds & characterLooks on replanned P2, got ids=%v looks=%v", gotP2.CharacterIDs, gotP2.CharacterLooks)
	}
	if len(gotP2.PropIDs) != 1 || gotP2.PropIDs[0] != "prop_1" || gotP2.SceneID != "scene_1" {
		t.Fatalf("expected canonical prop_1 & scene_1, got props=%v scene=%q", gotP2.PropIDs, gotP2.SceneID)
	}
	if gotP2.ImageID != "img_existing_p2" || gotP2.ImageRunID != "run_existing_p2" {
		t.Fatalf("single-slide replan must preserve existing rendered image binding until user redraws, got %+v", gotP2)
	}
	// Neighbors P1, P3, P4 must be 100% untouched!
	if resp1.Batch.Items[0].PlanSlides[0].Theme != "P1开场：风雪夜柴房门栓被铁靴踹裂" ||
		resp1.Batch.Items[0].PlanSlides[2].Theme != "P3承接：周管家举着灯笼逼近草席半步" ||
		resp1.Batch.Items[0].PlanSlides[3].Theme != "P4结尾：碎银底部的官印露出一角" {
		t.Fatalf("neighboring slides were unexpectedly mutated: %+v", resp1.Batch.Items[0].PlanSlides)
	}

	// 2. Verify keepLayout=true locks existing layout ("SB-006").
	novelDocLocked := resp1.Batch
	novelDocLocked.Items[0].PlanSlides[1].Layout = "SB-006"
	srv.xhsBatch().mu.Lock()
	_ = srv.xhsBatch().saveDocLocked(&novelDocLocked)
	srv.xhsBatch().mu.Unlock()

	rrKeep := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+novelDoc.ID+"/items/ep1/slides/1/plan", map[string]any{
		"keepLayout": true,
	})
	if rrKeep.Code != 200 {
		t.Fatalf("single-slide plan with keepLayout failed: %d %s", rrKeep.Code, rrKeep.Body.String())
	}
	var respKeep struct {
		Slide BatchSlidePlan `json:"slide"`
	}
	_ = json.Unmarshal(rrKeep.Body.Bytes(), &respKeep)
	if respKeep.Slide.Layout != "SB-006" {
		t.Fatalf("expected keepLayout=true to preserve SB-006, got %q", respKeep.Slide.Layout)
	}

	// Part B: Standard XHS Batch single-slide re-plan respects IPRefModeCoverSummary on middle slide.
	refFile := filepath.Join(t.TempDir(), "ip.png")
	_ = os.WriteFile(refFile, makeSolidPNGBytes(t, 8, 8, color.RGBA{R: 255, A: 255}), 0o644)
	xhsDoc := XHSBatchDoc{
		ID:           "xhsb_replan_xhs_333",
		WorkflowKind: WorkflowKindXHSBatch,
		Title:        "咖啡干货批次",
		Status:       "paused_plan_review",
		Persona: PersonaProfile{
			Name:      "咖啡师阿白",
			Niche:     "手冲咖啡教程",
			IPRefMode: IPRefModeCoverSummary,
			RefSpecs:  []generateItemRef{{Path: refFile, Role: "角色长相"}},
		},
		VisualConfig: BatchVisualConfig{Style1: "FA-001", Ratio: "3:4", IPRefMode: IPRefModeCoverSummary},
		CopyConfig:   BatchCopyConfig{ModelRef: "mockreplan:txt-replan"},
		Items: []BatchTopicItem{
			{
				ID:     "t1",
				Index:  0,
				Topic:  "手冲咖啡水温控制指南",
				Status: "plan_ready",
				PlanSlides: []BatchSlidePlan{
					{Index: 0, Role: "cover", Title: "封面", Theme: "小红书封面图：手冲不苦秘诀"},
					{Index: 1, Role: "body", Title: "旧要点", Theme: "旧的水温泛泛介绍"},
					{Index: 2, Role: "summary", Title: "总结", Theme: "收藏照着冲"},
				},
			},
		},
	}
	srv.xhsBatch().mu.Lock()
	_ = srv.xhsBatch().saveDocLocked(&xhsDoc)
	srv.xhsBatch().mu.Unlock()

	rrXHS := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+xhsDoc.ID+"/items/t1/slides/1/plan", map[string]any{
		"instruction": "给出浅烘与深烘具体度数对比",
	})
	if rrXHS.Code != 200 {
		t.Fatalf("XHS single-slide plan failed: %d %s", rrXHS.Code, rrXHS.Body.String())
	}
	var respXHS struct {
		Batch XHSBatchDoc    `json:"batch"`
		Slide BatchSlidePlan `json:"slide"`
	}
	_ = json.Unmarshal(rrXHS.Body.Bytes(), &respXHS)
	if !strings.Contains(respXHS.Slide.Theme, "88 度") || respXHS.Slide.UseRef == nil || *respXHS.Slide.UseRef {
		t.Fatalf("expected XHS middle slide updated with cover_summary useRef=false, got %+v (useRef=%v)", respXHS.Slide, respXHS.Slide.UseRef)
	}
	if respXHS.Batch.Items[0].PlanSlides[0].Theme != "小红书封面图：手冲不苦秘诀" ||
		respXHS.Batch.Items[0].PlanSlides[2].Theme != "收藏照着冲" {
		t.Fatalf("XHS neighboring slides mutated: %+v", respXHS.Batch.Items[0].PlanSlides)
	}
}

func TestStoryboardDefaultComicNarrationAndBubbleEnabled(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	layoutsJSON := `[
		{"id":"SC-001","category":"social","name":"上文下图社媒卡","prompt_zh":"上方留白写标题，下方画主图。"},
		{"id":"SB-002","category":"comic-storyboard","name":"四格起承转合","prompt_zh":"四格漫画分镜起承转合。"},
		{"id":"SB-004","category":"comic-storyboard","name":"动作连击分镜","prompt_zh":"动作连击多格漫画分镜。"}
	]`
	_ = os.WriteFile(filepath.Join(srv.PackDir, "references", "layouts.json"), []byte(layoutsJSON), 0o644)
	if loadedPack, lErr := resources.Load(srv.PackDir); lErr == nil {
		resources.SetCurrent(loadedPack)
	}
	_, _, _ = setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 25 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 2)
	srv.xhsBatch().SetParentContext(ctx)

	h := srv.Handler()
	const narrTag = "【在图片上方或底部有清晰的旁白陈述】"
	const bubTag = "【气泡文字清晰】"

	// 1. Verify /api/prompt stitches both keywords when comicNarration & comicBubble are checked on SB-002.
	rrPrompt := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"style":          "FA-002",
		"layout":         "SB-002",
		"theme":          "韩立夜探神手谷",
		"mode":           "graphic-text",
		"comicNarration": true,
		"comicBubble":    true,
	})
	if rrPrompt.Code != 200 {
		t.Fatalf("/api/prompt failed: %d %s", rrPrompt.Code, rrPrompt.Body.String())
	}
	if !strings.Contains(rrPrompt.Body.String(), narrTag) || !strings.Contains(rrPrompt.Body.String(), bubTag) {
		t.Fatalf("/api/prompt missing comic tags: %s", rrPrompt.Body.String())
	}

	// 2. Verify novel_promo defaults ComicNarration=false (no explanatory prose narration boxes on SB-*)
	// and ComicBubble=true (dialogue bubbles, SFX onomatopoeia, impact keywords allowed), while SC-*
	// social cards keep full graphic-text instructions, and per-slide toggles override cleanly (#367).
	tVal := true
	fVal := false
	doc := XHSBatchDoc{
		ID:           "batch_comic_defaults_335",
		WorkflowKind: "novel_promo",
		Title:        "分镜默认关闭讲解文字并保留对白音效回归测试",
		Status:       "paused_plan_review",
		NovelBible:   &NovelBible{Title: "凡人测试", Style: "FA-002"},
		VisualConfig: BatchVisualConfig{
			ModelRef:   "mockxhs:img-1",
			Style1:     "FA-002",
			Resolution: "1k",
			Ratio:      "3:4",
			// ComicNarration & ComicBubble intentionally left nil -> novel_promo defaults to narration=false, bubble=true!
		},
		CopyConfig: BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mockxhs:txt-1"},
		Items: []BatchTopicItem{
			{
				ID:         "ep_comic",
				Index:      0,
				Topic:      "七玄门暗流",
				ImageCount: 4,
				Enabled:    true,
				Status:     "plan_ready",
				PlanSlides: []BatchSlidePlan{
					{Index: 0, Role: "cover", VisualKind: "cover", Layout: "SC-001", Theme: "封面：山雨欲来"},
					{Index: 1, Role: "body", VisualKind: "comic_panel", Layout: "SB-002", Theme: "对峙：墨大夫缓缓转身，铛！铁剑出鞘"},
					{Index: 2, Role: "body", VisualKind: "comic_panel", Layout: "SB-004", Theme: "旁白说明测试：少年贴墙屏息", ComicNarration: &tVal, ComicBubble: &fVal},
					{Index: 3, Role: "body", VisualKind: "comic_panel", Layout: "SB-004", Theme: "纯动作无字潜行", ComicNarration: &fVal, ComicBubble: &fVal},
				},
			},
		},
	}
	srv.xhsBatch().mu.Lock()
	_ = srv.xhsBatch().saveDocLocked(&doc)
	srv.xhsBatch().mu.Unlock()

	rrRun := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+doc.ID+"/items/ep_comic/run", map[string]any{"redraw": false})
	if rrRun.Code != 200 {
		t.Fatalf("run single topic failed: %d %s", rrRun.Code, rrRun.Body.String())
	}
	doneDoc := waitForBatchStatus(t, srv, doc.ID, "completed")
	ep := doneDoc.Items[0]
	if ep.Status != "done" || len(ep.PlanSlides) != 4 {
		t.Fatalf("expected ep_comic done with 4 slides, got status=%q err=%q", ep.Status, ep.Error)
	}

	im0, err := srv.DB.GetImage(ep.PlanSlides[0].ImageID)
	if err != nil {
		t.Fatalf("GetImage slide 0 failed: %v", err)
	}
	if strings.Contains(im0.Prompt, narrTag) || strings.Contains(im0.Prompt, bubTag) || !strings.Contains(im0.Prompt, "图片必须有文字") {
		t.Fatalf("SC-001 social card must keep full graphic-text suffix and omit comic tags, got: %s", im0.Prompt)
	}

	im1, err := srv.DB.GetImage(ep.PlanSlides[1].ImageID)
	if err != nil {
		t.Fatalf("GetImage slide 1 failed: %v", err)
	}
	if strings.Contains(im1.Prompt, narrTag) || strings.Contains(im1.Prompt, "图片必须有文字") || !strings.Contains(im1.Prompt, "漫画分镜禁写讲解旁白框") {
		t.Fatalf("SB-002 in novel_promo must default to no explanatory narration boxes while keeping bubbles/SFX/keywords, got: %s", im1.Prompt)
	}

	im2, err := srv.DB.GetImage(ep.PlanSlides[2].ImageID)
	if err != nil {
		t.Fatalf("GetImage slide 2 failed: %v", err)
	}
	if !strings.Contains(im2.Prompt, narrTag) || strings.Contains(im2.Prompt, bubTag) {
		t.Fatalf("SB-004 slide with explicit ComicNarration=true & ComicBubble=false must keep narration tag and omit bubble tag, got: %s", im2.Prompt)
	}

	im3, err := srv.DB.GetImage(ep.PlanSlides[3].ImageID)
	if err != nil {
		t.Fatalf("GetImage slide 3 failed: %v", err)
	}
	if !strings.Contains(im3.Prompt, "纯视觉无字漫画分镜") || strings.Contains(im3.Prompt, narrTag) {
		t.Fatalf("SB-004 slide with both ComicNarration=false & ComicBubble=false must enforce pure visual comic panel, got: %s", im3.Prompt)
	}
}

func TestAutopilotQuotaBoundedListRunPausesAtExactCount(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	_, _, imgHits := setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 25 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 3)
	srv.xhsBatch().SetParentContext(ctx)

	// Simulate user manually completing topics 1 & 2, with topics 3..8 (6 remaining) pending under GatePlanEach.
	existing := XHSBatchDoc{
		ID:            "xhsb_ap_list_336",
		Title:         "打样后定量连做测试",
		GateMode:      GatePlanEach,
		StyleStrategy: StyleStrategySingle,
		Status:        "paused_plan_review",
		Persona:       PersonaProfile{Name: "效率博主", Niche: "AI 工作流", DefaultImageCount: 2},
		VisualConfig:  BatchVisualConfig{ModelRef: "mockxhs:img-1", Style1: "FA-001", Resolution: "1k", Ratio: "3:4"},
		CopyConfig:    BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mockxhs:txt-1"},
		Items: []BatchTopicItem{
			{ID: "t1", Index: 0, Topic: "手动第 1 篇", ImageCount: 2, Enabled: true, Status: "done"},
			{ID: "t2", Index: 1, Topic: "手动第 2 篇", ImageCount: 2, Enabled: true, Status: "done"},
			{ID: "t3", Index: 2, Topic: "连做第 3 篇", ImageCount: 2, Enabled: true, Status: "pending"},
			{ID: "t4", Index: 3, Topic: "连做第 4 篇", ImageCount: 2, Enabled: true, Status: "pending"},
			{ID: "t5", Index: 4, Topic: "连做第 5 篇", ImageCount: 2, Enabled: true, Status: "pending"},
			{ID: "t6", Index: 5, Topic: "连做第 6 篇", ImageCount: 2, Enabled: true, Status: "pending"},
			{ID: "t7", Index: 6, Topic: "留待下轮第 7 篇", ImageCount: 2, Enabled: true, Status: "pending"},
			{ID: "t8", Index: 7, Topic: "留待下轮第 8 篇", ImageCount: 2, Enabled: true, Status: "pending"},
		},
	}
	srv.xhsBatch().mu.Lock()
	_ = srv.xhsBatch().saveDocLocked(&existing)
	srv.xhsBatch().mu.Unlock()

	h := srv.Handler()
	rrAp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/autopilot", map[string]any{
		"count": 4,
		"batch": existing,
	})
	if rrAp.Code != 200 {
		t.Fatalf("start autopilot failed: %d %s", rrAp.Code, rrAp.Body.String())
	}

	paused := waitForBatchStatus(t, srv, existing.ID, "paused")
	if paused.RunQuotaTarget != 4 || paused.RunQuotaCompleted != 4 || paused.RunQuotaRemaining != 0 {
		t.Fatalf("unexpected quota counters: target=%d completed=%d remaining=%d",
			paused.RunQuotaTarget, paused.RunQuotaCompleted, paused.RunQuotaRemaining)
	}
	// Topics 0..5 must be done; Topics 6..7 must remain pending!
	for i := 0; i < 6; i++ {
		if paused.Items[i].Status != "done" {
			t.Fatalf("expected item %d to be done, got %q (err=%q)", i, paused.Items[i].Status, paused.Items[i].Error)
		}
	}
	for i := 6; i < 8; i++ {
		if paused.Items[i].Status != "pending" {
			t.Fatalf("expected item %d beyond quota to remain pending, got %q", i, paused.Items[i].Status)
		}
	}
	// 4 topics * 2 images each = 8 images generated in this autopilot round.
	if imgHits.Load() != 8 {
		t.Fatalf("expected 8 images generated for 4 topics, got %d", imgHits.Load())
	}
	if !strings.Contains(paused.PauseReason, "4 篇") {
		t.Fatalf("expected pauseReason mentioning 4 completed posts, got %q", paused.PauseReason)
	}
}

func TestNovelAutopilotBookAutoSliceIncrementalBibleAndOptionalCoreRefs(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	layoutsJSON := `[
		{"id":"SC-001","category":"social","name":"大标题封面卡","prompt_zh":"封面卡。"},
		{"id":"SB-002","category":"comic-storyboard","name":"四格起承转合","prompt_zh":"四格漫画分镜。"},
		{"id":"IP-002","category":"ip","name":"角色三视图","prompt_zh":"角色三视图定妆卡。"}
	]`
	_ = os.WriteFile(filepath.Join(srv.PackDir, "references", "layouts.json"), []byte(layoutsJSON), 0o644)
	if loadedPack, lErr := resources.Load(srv.PackDir); lErr == nil {
		resources.SetCurrent(loadedPack)
	}

	var analyzeSliceCalls atomic.Int32
	var capturedAnalyzeUserMsgs []string
	var mu sync.Mutex

	var pngBuf bytes.Buffer
	testImg := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			testImg.Set(x, y, color.RGBA{R: 180, G: 90, B: 60, A: 255})
		}
	}
	_ = png.Encode(&pngBuf, testImg)
	b64PNG := base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	var imgGenCalls atomic.Int32
	mockNovel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			sysMsg := ""
			usrMsg := ""
			if len(req.Messages) > 0 {
				sysMsg = req.Messages[0].Content
			}
			if len(req.Messages) > 1 {
				usrMsg = req.Messages[1].Content
			}
			var reply string
			if strings.Contains(sysMsg, "一致性设定圣经（bible）") {
				n := analyzeSliceCalls.Add(1)
				mu.Lock()
				capturedAnalyzeUserMsgs = append(capturedAnalyzeUserMsgs, usrMsg)
				mu.Unlock()
				if n == 1 {
					reply = `{
						"storyCore":"韩立离开神手谷初入太南小会，与新登场女主南宫婉因奇虫交易产生交锋",
						"pacingReason":"拆为2集",
						"bible":{
							"title":"凡人连载测试",
							"genre":"古风仙侠",
							"eraSpec":"架空五代北宋修仙界青衫布衣与坊市楼阁",
							"worldSummary":"水墨冷青仙侠气韵",
							"characters":[
								{"id":"char_1","name":"韩立","roleTag":"男主","scope":"core","baseFeatures":"相貌平平皮肤微黑目光沉静","appearance":"十八岁青衫少年背负药篓"},
								{"id":"char_2","name":"南宫婉","roleTag":"女主","scope":"core","baseFeatures":"清丽绝俗凤目微挑气质清冷","appearance":"素白宫装长裙挽云髻"},
								{"id":"char_3","name":"茶棚酒保","roleTag":"路人","scope":"ephemeral","baseFeatures":"麻脸短须","appearance":"灰布短褐肩搭白巾"}
							],
							"props":[{"id":"prop_1","name":"掌天瓶","scope":"core","description":"寸许高墨绿小瓶刻满淡金叶纹"}],
							"scenes":[{"id":"scene_1","name":"太南谷坊市","scope":"arc","description":"青石长街云雾缭绕古木阁楼林立"}]
						},
						"episodes":[
							{"topic":"自动续集3：初探太南坊市","openingHook":"青石阶前摊主亮出残图","angle":"信息差试探","sourceExcerpt":"茶棚酒保忙着添茶，我按捺不动声色蹲下查验残片","payoff":"低价买下残图","cliffhanger":"白衣女子突然开口叫住我","imageCount":2},
							{"topic":"自动续集4：素衣女修截胡","openingHook":"南宫婉指尖轻叩玉匣","angle":"筹码博弈","sourceExcerpt":"她出双倍灵石逼我让出残片，我反手提出以丹换物","payoff":"达成密约各取所需","cliffhanger":"坊市外骤起禁制警钟","imageCount":2}
						]
					}`
				} else {
					reply = `{
						"storyCore":"禁地血色试炼开启，韩立与南宫婉被迫联手破阵",
						"pacingReason":"拆为2集",
						"bible":{
							"title":"凡人连载测试",
							"genre":"古风仙侠",
							"eraSpec":"架空五代北宋修仙界青衫布衣与坊市楼阁",
							"worldSummary":"水墨冷青仙侠气韵",
							"characters":[
								{"id":"char_1","name":"韩立","roleTag":"男主","scope":"core","baseFeatures":"相貌平平皮肤微黑目光沉静","appearance":"十八岁青衫少年背负药篓"},
								{"id":"char_2","name":"南宫婉","roleTag":"女主","scope":"core","baseFeatures":"清丽绝俗凤目微挑气质清冷","appearance":"素白宫装长裙挽云髻"}
							],
							"props":[],
							"scenes":[{"id":"scene_2","name":"血色禁地石殿","scope":"arc","description":"幽暗古石殿藤蔓缠绕残破阵盘"}]
						},
						"episodes":[
							{"topic":"自动续集5：禁地石殿破阵","openingHook":"阵纹亮起刺目血光","angle":"生死联手","sourceExcerpt":"我祭出青竹蜂云剑斩断石锁","payoff":"破开外层禁制","cliffhanger":"殿心石棺悄然滑开","imageCount":2},
							{"topic":"自动续集6：墨蛟苏醒（应保留待做）","openingHook":"幽潭翻涌黑鳞破水","angle":"绝境逢生","sourceExcerpt":"墨蛟怒吼扑出水面","payoff":"抢先夺下灵草","cliffhanger":"出口石门正在合拢","imageCount":2}
						]
					}`
				}
			} else if strings.Contains(sysMsg, "分镜") {
				reply = `{
					"slides":[
						{"role":"cover","visualKind":"cover","layout":"SC-001","title":"悬念封面","theme":"太南暗流涌动","characterIds":["char_1"]},
						{"role":"body","visualKind":"comic_panel","layout":"SB-002","title":"四格交锋","theme":"韩立与南宫婉隔案对视试探","characterIds":["char_1","char_2"],"sceneId":"scene_1"}
					]
				}`
			} else {
				reply = `{"titles":["太南坊市暗流！这一手反制绝了"],"content":"推文导读正文内容。","tags":["小说推文","漫画推文"]}`
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
			})
		case strings.HasSuffix(r.URL.Path, "/images/generations"), strings.HasSuffix(r.URL.Path, "/images/edits"):
			imgGenCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"b64_json": b64PNG}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mockNovel.Close)

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mocknovelap",
			Name:    "MockNovelAP",
			Kind:    "openai",
			Purpose: "both",
			BaseURL: mockNovel.URL + "/v1",
			Enabled: true,
			Models: []settings.Model{
				{ID: "txt-ap", Label: "Txt AP", Kind: "text"},
				{ID: "img-ap", Label: "Img AP", Kind: "image"},
			},
		})
		return nil
	})
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}
	_ = secrets.Set("provider:mocknovelap", "sk-ap-key")

	srv.xhsBatch().pollInterval = 25 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 3)
	srv.xhsBatch().SetParentContext(ctx)
	h := srv.Handler()

	// 1. Import a multi-chapter novel book (~10,000+ runes) so auto-slicing has plenty of unread chapters.
	var bookSb strings.Builder
	for chNum := 1; chNum <= 6; chNum++ {
		bookSb.WriteString("第" + string(rune('零'+chNum)) + "章 风起青萍\n\n")
		for p := 0; p < 35; p++ {
			bookSb.WriteString("山风掠过青石台阶，少年背着竹篓踏入雾气弥漫的山谷，袖中紧握那只墨绿小瓶，步步谨慎不敢露半分破绽。\n\n")
		}
	}
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "凡人连载测试",
		"text":        bookSb.String(),
		"windowRunes": 2200,
	})
	if rrImp.Code != 200 {
		t.Fatalf("import book failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book struct {
			ID         string `json:"id"`
			TotalRunes int    `json:"totalRunes"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)
	bookID := impResp.Book.ID
	if bookID == "" || impResp.Book.TotalRunes < 8000 {
		t.Fatalf("unexpected imported book: %+v", impResp.Book)
	}

	// 2. Seed protagonist locked ref image & a persisted 4-node canvas doc.
	heroRefPath := filepath.Join(t.TempDir(), "hanli_ref.png")
	_ = os.WriteFile(heroRefPath, pngBuf.Bytes(), 0o644)

	rrPutCanvas := doReq(t, h, srv.Token, http.MethodPut, "/api/docs/canvas/cv_novel_ap_336", map[string]any{
		"name": "凡人连载测试·第1章",
		"data": map[string]any{
			"format": 2,
			"nodes": []any{
				map[string]any{"id": "nb1", "type": "novel_book", "bookId": bookID, "sliceStartRune": 0, "sliceEndRune": 2200},
				map[string]any{"id": "ns1", "type": "novel_source", "bookId": bookID, "sliceStartRune": 0, "sliceEndRune": 2200, "episodes": []any{}},
				map[string]any{"id": "nbi1", "type": "novel_bible", "novelTitle": "凡人连载测试", "characters": []any{}},
				map[string]any{"id": "nd1", "type": "novel_director", "batchId": "xhsb_novel_ap_336"},
			},
			"edges": []any{},
		},
	})
	if rrPutCanvas.Code != 200 {
		t.Fatalf("put canvas doc failed: %d %s", rrPutCanvas.Code, rrPutCanvas.Body.String())
	}

	// 3. Seed batch where episodes 1 & 2 were already manually tuned and completed.
	seedBatch := XHSBatchDoc{
		ID:             "xhsb_novel_ap_336",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyHybridPromo,
		Title:          "凡人连载测试",
		CanvasID:       "cv_novel_ap_336",
		NodeID:         "nd1",
		Status:         "paused",
		NovelBible: &NovelBible{
			Title:   "凡人连载测试",
			Genre:   "古风仙侠",
			EraSpec: "架空五代北宋修仙界青衫布衣与坊市楼阁",
			Style:   "FA-002",
			Characters: []NovelCharacter{
				{
					ID:           "char_1",
					Name:         "韩立",
					RoleTag:      "男主",
					Scope:        "core",
					BaseFeatures: "相貌平平皮肤微黑目光沉静",
					Appearance:   "十八岁青衫少年背负药篓",
					RefSpecs:     []generateItemRef{{Path: heroRefPath, Role: "角色长相", Label: "韩立"}},
				},
			},
		},
		VisualConfig: BatchVisualConfig{
			ModelRef:   "mocknovelap:img-ap",
			Style1:     "FA-002",
			Resolution: "1k",
			Ratio:      "3:4",
			IPRefMode:  IPRefModeAll,
		},
		CopyConfig: BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mocknovelap:txt-ap"},
		Items: []BatchTopicItem{
			{ID: "ep1", Index: 0, Topic: "手动第1集：初入七玄门", Payoff: "拜入墨大夫门下", Cliffhanger: "暗室微光隐现", ImageCount: 2, Enabled: true, Status: "done"},
			{ID: "ep2", Index: 1, Topic: "手动第2集：拾获小绿瓶", Payoff: "参透催熟灵药玄机", Cliffhanger: "墨大夫眼神渐起杀意", ImageCount: 2, Enabled: true, Status: "done"},
		},
	}
	srv.xhsBatch().mu.Lock()
	_ = srv.xhsBatch().saveDocLocked(&seedBatch)
	srv.xhsBatch().mu.Unlock()

	// 4. Launch Autopilot with count=3 and AutoCoreCharacterRefs=true!
	// Each slice returns 2 episodes, so 2 slices -> 4 new episodes (ep3, ep4, ep5, ep6);
	// Autopilot must execute EXACTLY 3 (ep3, ep4, ep5), then pause cleanly while keeping ep6 pending!
	rrStartAp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/autopilot", map[string]any{
		"count": 3,
		"batch": seedBatch,
		"novelAutopilot": map[string]any{
			"enabled":               true,
			"bookId":                bookID,
			"nextStartRune":         2200,
			"windowRunes":           2200,
			"splitMode":             "episodes",
			"episodeCountAuto":      true,
			"defaultImageCount":     2,
			"narrativePov":          "first_person",
			"adaptStyle":            "viral_hook",
			"analyzeModelRef":       "mocknovelap:txt-ap",
			"autoCoreCharacterRefs": true,
		},
	})
	if rrStartAp.Code != 200 {
		t.Fatalf("start novel autopilot failed: %d %s", rrStartAp.Code, rrStartAp.Body.String())
	}

	afterAp := waitForBatchStatus(t, srv, seedBatch.ID, "paused")
	if analyzeSliceCalls.Load() != 2 {
		t.Fatalf("expected exactly 2 auto-slice analyze calls to fulfill 3 episodes, got %d", analyzeSliceCalls.Load())
	}
	if afterAp.RunQuotaCompleted != 3 || afterAp.RunQuotaRemaining != 0 {
		t.Fatalf("expected 3 completed and 0 remaining quota, got completed=%d remaining=%d", afterAp.RunQuotaCompleted, afterAp.RunQuotaRemaining)
	}
	if len(afterAp.Items) != 6 {
		t.Fatalf("expected 6 total items (2 manual + 4 auto-sliced), got %d", len(afterAp.Items))
	}
	for i := 0; i < 5; i++ {
		if afterAp.Items[i].Status != "done" {
			t.Fatalf("expected item %d (%s) to be done, got %q (err=%q)", i, afterAp.Items[i].Topic, afterAp.Items[i].Status, afterAp.Items[i].Error)
		}
	}
	// Item 5 (the 4th episode from slice 2) must remain pending with AutoAppended=true so zero book text is lost!
	if afterAp.Items[5].Status != "pending" || !afterAp.Items[5].AutoAppended {
		t.Fatalf("expected trailing sliced episode 6 to stay pending & AutoAppended=true, got status=%q autoAppended=%v",
			afterAp.Items[5].Status, afterAp.Items[5].AutoAppended)
	}

	// Verify previousContext continuity was injected into slice analysis!
	mu.Lock()
	firstSlicePrompt := ""
	if len(capturedAnalyzeUserMsgs) > 0 {
		firstSlicePrompt = capturedAnalyzeUserMsgs[0]
	}
	mu.Unlock()
	if !strings.Contains(firstSlicePrompt, "墨大夫眼神渐起杀意") {
		t.Fatalf("expected previousContext from ep2 cliffhanger in auto-slice prompt, got: %s", firstSlicePrompt)
	}

	// Verify Bible: 韩立 kept original heroRefPath; 南宫婉 (core) got an auto-generated ref sheet; 茶棚酒保 (ephemeral) did NOT!
	var hanli, nangong, passerby *NovelCharacter
	for i := range afterAp.NovelBible.Characters {
		ch := &afterAp.NovelBible.Characters[i]
		switch ch.Name {
		case "韩立":
			hanli = ch
		case "南宫婉":
			nangong = ch
		case "茶棚酒保":
			passerby = ch
		}
	}
	if hanli == nil || len(hanli.RefSpecs) == 0 || hanli.RefSpecs[0].Path != heroRefPath {
		t.Fatalf("expected 韩立 to retain original locked ref sheet %q, got %+v", heroRefPath, hanli)
	}
	if nangong == nil || len(nangong.RefSpecs) == 0 || strings.TrimSpace(nangong.RefSpecs[0].Path) == "" {
		t.Fatalf("expected new core character 南宫婉 to receive auto-generated ref sheet, got %+v", nangong)
	}
	if passerby == nil || len(passerby.RefSpecs) != 0 {
		t.Fatalf("expected ephemeral character 茶棚酒保 NOT to generate ref sheet, got %+v", passerby)
	}
	// Total image generations = 4 newly unlocked non-ephemeral Bible assets (南宫婉 + prop + 2 scenes) + 3 episodes * 2 slides = 10 (#368)!
	if imgGenCalls.Load() != 10 {
		t.Fatalf("expected 10 total image calls (4 non-ephemeral Bible sheets + 3*2 slides), got %d", imgGenCalls.Load())
	}

	// Verify persisted Canvas doc was automatically updated with advanced book cursor & 6 episodes!
	rrGetCanvas := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas/cv_novel_ap_336", nil)
	if rrGetCanvas.Code != 200 {
		t.Fatalf("get synced canvas doc failed: %d", rrGetCanvas.Code)
	}
	if !strings.Contains(rrGetCanvas.Body.String(), "自动续集6") || !strings.Contains(rrGetCanvas.Body.String(), "南宫婉") {
		t.Fatalf("expected persisted canvas doc to contain synced episodes and merged bible: %s", rrGetCanvas.Body.String())
	}
}
