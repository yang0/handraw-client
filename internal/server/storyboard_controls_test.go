package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func TestStoryboardStrategyNormalizationAndPromptBlock(t *testing.T) {
	st := NormalizeStoryboardStrategy(&StoryboardStrategy{
		PresetID:         "cinematic",
		TargetImageCount: 25, // clamps to 20
		TextDensity:      "minimal",
		ShotBias:         "closeup",
		GlobalPromptRule: "冷青雨夜电影打光",
		AvoidRule:        "不要现代字体",
		CustomSystemHint: "第1镜从手部特写切入",
	})
	if st == nil {
		t.Fatalf("expected non-nil normalized strategy")
	}
	if st.TargetImageCount != 20 {
		t.Fatalf("expected clamped targetImageCount=20, got %d", st.TargetImageCount)
	}
	block := buildStoryboardStrategyPromptBlock(st)
	for _, want := range []string{"精简气泡", "多特写重情绪", "冷青雨夜电影打光", "不要现代字体", "第1镜从手部特写切入"} {
		if !strings.Contains(block, want) {
			t.Fatalf("expected prompt block to contain %q, got:\n%s", want, block)
		}
	}
}

func TestReplanPreserveLockedAndSlideOps(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "storyboard-ops.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	var capturedPrompts []string
	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/ai/chat" && r.URL.Path != "/api/v1/ai/chat" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
			return
		}
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		userMsg := ""
		for _, m := range body.Messages {
			if m.Role == "user" {
				userMsg += m.Content
			}
		}
		capturedPrompts = append(capturedPrompts, userMsg)
		reply := func(txt string) {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "content": txt, "text": txt})
		}
		switch {
		case strings.Contains(userMsg, "【插入位置】"):
			reply(`{"slide":{"role":"body","visualKind":"comic_panel","title":"过渡特写","theme":"冷雨落在青石巷口，韩立垂眸凝视掌中微光闪烁的绿瓶，指节因用力而发白。","layout":"SB-006","characterIds":["char_1"],"sceneId":"scene_1"}}`)
		case strings.Contains(userMsg, "【原分镜"):
			reply(`{"slides":[{"title":"拆分上镜","theme":"青牛镇酒楼木门被风猛然推开，韩立提着旧包袱踏入微暗大堂。","layout":"SB-006"},{"title":"拆分下镜","theme":"酒楼柜台后三叔猛地抬头，看见浑身湿透的韩立露出惊愕神色。","layout":"SB-003"}]}`)
		case strings.Contains(userMsg, "【待修订分镜列表】"):
			reply(`{"patches":[{"index":1,"text":"黄昏逆光洒满山村土路，韩立回头望向挥手送行的韩父韩母，眼眶微红。"}]}`)
		default:
			reply(`{"slides":[{"role":"cover","visualKind":"comic_panel","layout":"SB-006","title":"新镜1","theme":"AI生成的新第1镜，应被锁定镜覆盖","characterIds":["char_1"],"sceneId":"scene_1"},{"role":"body","visualKind":"comic_panel","layout":"SB-003","title":"新镜2","theme":"青牛镇泥泞官道上，三叔拉紧马车缰绳回身催促韩立快步上车。","characterIds":["char_1"],"sceneId":"scene_1"},{"role":"summary","visualKind":"cliffhanger","layout":"SB-005","title":"新镜3","theme":"暮色笼罩七玄门山门，韩立仰望云雾深处石阶，掌中木牌隐隐发烫。","characterIds":["char_1"],"sceneId":"scene_1"}]}`)
		}
	}))
	defer aiSrv.Close()

	origToken, origErr := secrets.Get(secrets.SiteToken)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_sb_835")
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})

	s := &Server{
		DB:     db,
		Site:   site.NewWithBase(aiSrv.URL, "0.6.60-test"),
		cache:  map[string]cached{},
		events: newHub(),
	}
	runner := s.xhsBatch()

	doc := &XHSBatchDoc{
		ID:             "batch-835",
		Title:          "凡人修仙传测试",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyHybridPromo,
		StyleStrategy:  StyleStrategySingle,
		Status:         "paused_plan_review",
		VisualConfig:   BatchVisualConfig{Style1: "FA-002", Ratio: "3:4"},
		CopyConfig:     BatchCopyConfig{ModelRef: "site:test-model"},
		NovelBible: &NovelBible{
			Title: "凡人修仙传",
			Characters: []NovelCharacter{
				{ID: "char_1", Name: "韩立", Appearance: "十岁山村少年粗布短褐"},
			},
			Scenes: []NovelScene{
				{ID: "scene_1", Name: "山村土路", Description: "清晨薄雾泥路"},
			},
		},
		Items: []BatchTopicItem{
			{
				ID:         "ep1",
				Index:      0,
				Topic:      "第一章 离村",
				ImageCount: 3,
				Enabled:    true,
				Status:     "plan_ready",
				RunID:      "run-keep-1",
				PlanSlides: []BatchSlidePlan{
					{Index: 0, Role: "cover", Title: "锁定开场", Theme: "用户满意的已锁定第1镜画面", ImageID: "img-locked-1", ImageRunID: "run-keep-1", Locked: true, CharacterIDs: []string{"char_1"}, SceneID: "scene_1"},
					{Index: 1, Role: "body", Title: "旧镜2", Theme: "旧的第2镜内容", CharacterIDs: []string{"char_1"}, SceneID: "scene_1"},
					{Index: 2, Role: "summary", Title: "旧镜3", Theme: "旧的第3镜内容", CharacterIDs: []string{"char_1"}, SceneID: "scene_1"},
				},
			},
		},
	}
	runner.mu.Lock()
	if err := runner.saveDocLocked(doc); err != nil {
		runner.mu.Unlock()
		t.Fatalf("save seed doc: %v", err)
	}
	savedDoc, _ := runner.loadDoc(doc.ID)
	runner.mu.Unlock()

	// 1) Replan with PreserveLocked=true and structured StoryboardStrategy
	replanned, err := runner.replanAll(context.Background(), doc.ID, batchReplanRequest{
		RequestID:      "req-replan-1",
		UpdatedAt:      savedDoc.UpdatedAt,
		PreserveLocked: true,
		Direction:      "加强离别情绪",
		StoryboardStrategy: &StoryboardStrategy{
			PresetID:         "cinematic",
			TextDensity:      "minimal",
			ShotBias:         "closeup",
			GlobalPromptRule: "清晨柔雾电影打光",
		},
	})
	if err != nil {
		t.Fatalf("replanAll: %v", err)
	}
	ep := replanned.Items[0]
	if len(ep.PlanSlides) != 3 {
		t.Fatalf("expected 3 slides, got %d", len(ep.PlanSlides))
	}
	// Locked slide P1 must remain verbatim with ImageID and RunID intact!
	if !ep.PlanSlides[0].Locked || ep.PlanSlides[0].Theme != "用户满意的已锁定第1镜画面" || ep.PlanSlides[0].ImageID != "img-locked-1" {
		t.Fatalf("locked slide P1 was not preserved verbatim: %+v", ep.PlanSlides[0])
	}
	if ep.RunID != "run-keep-1" {
		t.Fatalf("expected RunID preserved when locked slide has ImageID, got %q", ep.RunID)
	}
	// Unlocked slide P2 must be updated!
	if !strings.Contains(ep.PlanSlides[1].Theme, "青牛镇泥泞官道") {
		t.Fatalf("expected unlocked slide P2 replanned, got %q", ep.PlanSlides[1].Theme)
	}
	// Verify strategy & locked anchor were passed in prompt
	if len(capturedPrompts) == 0 || !strings.Contains(capturedPrompts[0], "清晨柔雾电影打光") || !strings.Contains(capturedPrompts[0], "已锁定分镜锚点") {
		t.Fatalf("expected strategy & locked anchor in prompt, got:\n%s", capturedPrompts[0])
	}

	// 2) Insert AI bridge slide after P1
	insRes, err := runner.InsertSlide(context.Background(), doc.ID, "ep1", 0, "ai", "补一镜绿瓶特写")
	if err != nil {
		t.Fatalf("InsertSlide ai: %v", err)
	}
	insBatch := insRes["batch"].(*XHSBatchDoc)
	if len(insBatch.Items[0].PlanSlides) != 4 || insBatch.Items[0].ImageCount != 4 {
		t.Fatalf("expected 4 slides after insert, got len=%d imgCnt=%d", len(insBatch.Items[0].PlanSlides), insBatch.Items[0].ImageCount)
	}
	if !strings.Contains(insBatch.Items[0].PlanSlides[1].Theme, "绿瓶") {
		t.Fatalf("unexpected inserted slide: %+v", insBatch.Items[0].PlanSlides[1])
	}

	// 3) Split unlocked slide P2 into 2 slides
	splitRes, err := runner.SplitSlide(context.Background(), doc.ID, "ep1", 1, "分上下拍")
	if err != nil {
		t.Fatalf("SplitSlide: %v", err)
	}
	splitBatch := splitRes["batch"].(*XHSBatchDoc)
	if len(splitBatch.Items[0].PlanSlides) != 5 {
		t.Fatalf("expected 5 slides after split, got %d", len(splitBatch.Items[0].PlanSlides))
	}

	// Splitting locked P1 must be rejected
	if _, err := runner.SplitSlide(context.Background(), doc.ID, "ep1", 0, ""); err == nil {
		t.Fatalf("expected error when splitting locked slide")
	}

	// 4) BatchPatchSlidePrompts respects skipLocked=true
	patchRes, err := runner.BatchPatchSlidePrompts(context.Background(), doc.ID, "ep1", []int{0, 1}, "改为黄昏逆光", "theme", true)
	if err != nil {
		t.Fatalf("BatchPatchSlidePrompts: %v", err)
	}
	if patchRes["updatedCount"].(int) != 1 {
		t.Fatalf("expected 1 unlocked slide updated, got %+v", patchRes["updatedCount"])
	}
	patchedBatch := patchRes["batch"].(*XHSBatchDoc)
	if patchedBatch.Items[0].PlanSlides[0].Theme != "用户满意的已锁定第1镜画面" {
		t.Fatalf("locked slide P1 should not be patched!")
	}
	if !strings.Contains(patchedBatch.Items[0].PlanSlides[1].Theme, "黄昏逆光") {
		t.Fatalf("expected unlocked slide P2 patched, got %q", patchedBatch.Items[0].PlanSlides[1].Theme)
	}
}
