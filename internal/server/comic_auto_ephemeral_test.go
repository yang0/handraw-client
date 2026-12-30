package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestComicAutoNormalizeNovelAssetScopeEphemeralAliases(t *testing.T) {
	for _, raw := range []string{"龙套", "路人", "龙套角色", "配角龙套", "ephemeral", "过场", "临时", "单章"} {
		if got := NormalizeNovelAssetScope(raw, "arc"); got != "ephemeral" {
			t.Fatalf("NormalizeNovelAssetScope(%q, %q) = %q, want %q", raw, "arc", got, "ephemeral")
		}
	}
	if got := NormalizeNovelAssetScope("核心", "arc"); got != "core" {
		t.Fatalf("expected core, got %q", got)
	}
	if got := NormalizeNovelAssetScope("", "arc"); got != "arc" {
		t.Fatalf("expected fallback arc, got %q", got)
	}
}

func TestComicAutoEphemeralCharacterTextReferenceAndRefSpecs(t *testing.T) {
	bible := &NovelBible{
		Title: "江湖客栈",
		Characters: []NovelCharacter{
			{
				ID:         "char_core",
				Name:       "沈砚",
				RoleTag:    "男主",
				Scope:      "core",
				Appearance: "黑衣劲装青年，眉宇冷峻",
				RefSpecs:   []generateItemRef{{Path: "assets/shenyan_turnaround.png"}},
			},
			{
				ID:         "char_extra_app",
				Name:       "客栈掌柜",
				RoleTag:    "龙套",
				Scope:      "龙套",
				Appearance: "微胖中年男人，留两撇八字胡，青布长衫",
				RefSpecs:   []generateItemRef{{Path: ""}}, // empty path must be skipped cleanly
			},
			{
				ID:       "char_extra_light",
				Name:     "报信小厮",
				RoleTag:  "路人小厮",
				Scope:    "ephemeral",
				Wardrobe: "灰褐短打麻衣，肩搭粗布汗巾",
				// Empty Appearance and empty RefSpecs
			},
			{
				ID:    "char_extra_age",
				Name:  "守门老卒",
				Scope: "ephemeral",
				Looks: []NovelCharacterLook{{ID: "look_1", Label: "默认常态", Age: "五十余岁"}},
			},
			{
				ID:    "char_extra_bare",
				Name:  "茶客甲",
				Scope: "ephemeral",
			},
		},
	}
	sl := BatchSlidePlan{
		Index:        0,
		Role:         "body",
		VisualKind:   "comic_panel",
		CharacterIDs: []string{"char_core", "char_extra_app", "char_extra_light", "char_extra_age", "char_extra_bare"},
	}

	specs, anchor := assembleNovelSlideRefsAndAnchors(bible, sl, 0, IPRefModeAll)

	// Only core character has a valid visual ref; empty paths must never leak into specs.
	if len(specs) != 1 {
		t.Fatalf("expected 1 valid visual ref spec (core char only), got %d: %+v", len(specs), specs)
	}
	if specs[0].Path != "assets/shenyan_turnaround.png" || specs[0].Label != "沈砚" {
		t.Fatalf("unexpected core ref spec: %+v", specs[0])
	}

	// Core character has visual ref -> should NOT get the no-ref ephemeral note.
	if !strings.Contains(anchor, "出场人物「沈砚」") {
		t.Fatalf("expected core character anchor line, got:\n%s", anchor)
	}
	for _, line := range strings.Split(anchor, "\n") {
		if strings.Contains(line, "沈砚") && strings.Contains(line, "无参考图") {
			t.Fatalf("core character with ref image must not carry no-ref note: %s", line)
		}
	}

	// Ephemeral character with Appearance -> emitted with text-only drawing hint.
	if !strings.Contains(anchor, "出场人物「客栈掌柜」") ||
		!strings.Contains(anchor, "微胖中年男人，留两撇八字胡，青布长衫") ||
		!strings.Contains(anchor, "（无参考图，请严格按以上文字外貌绘制）") {
		t.Fatalf("expected ephemeral appearance character text anchor + note, got:\n%s", anchor)
	}

	// Ephemeral character with only Wardrobe & RoleTag -> falls back cleanly to Wardrobe/RoleTag + note.
	var foundLight bool
	for _, line := range strings.Split(anchor, "\n") {
		if strings.Contains(line, "出场人物「报信小厮」") {
			foundLight = true
			if !strings.Contains(line, "灰褐短打麻衣") || !strings.Contains(line, "路人小厮") {
				t.Fatalf("expected fallback wardrobe/roleTag in light ephemeral anchor line, got: %s", line)
			}
			if !strings.Contains(line, "（无参考图，请严格按以上文字外貌绘制）") {
				t.Fatalf("expected ephemeral no-ref hint on light character line, got: %s", line)
			}
		}
	}
	if !foundLight {
		t.Fatalf("expected light ephemeral character line in anchor block, got:\n%s", anchor)
	}

	// Ephemeral character with only lk.Age -> emitted using Age + no-ref hint.
	if !strings.Contains(anchor, "出场人物「守门老卒」：五十余岁（无参考图，请严格按以上文字外貌绘制）") {
		t.Fatalf("expected age-only ephemeral character anchor line, got:\n%s", anchor)
	}

	// Bare ref-less ephemeral character with all text fields empty -> minimal fallback anchor emitted instead of skipped.
	if !strings.Contains(anchor, "出场人物「茶客甲」：按本镜剧情与时代背景绘制（无参考图，请结合剧情保持基础特征稳定）") {
		t.Fatalf("expected bare ephemeral character fallback anchor line, got:\n%s", anchor)
	}
}

func TestComicAutoBatchTopicItemJSONExplicitImageCountAuto(t *testing.T) {
	fixed := BatchTopicItem{ID: "ep_fixed", Topic: "固定页数", ImageCount: 5, ImageCountAuto: false}
	rawFixed, err := json.Marshal(fixed)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawFixed), `"imageCountAuto":false`) {
		t.Fatalf("expected explicit imageCountAuto:false on wire, got: %s", string(rawFixed))
	}

	autoItem := BatchTopicItem{ID: "ep_auto", Topic: "自动页数", ImageCount: 0, ImageCountAuto: true}
	rawAuto, err := json.Marshal(autoItem)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawAuto), `"imageCountAuto":true`) {
		t.Fatalf("expected explicit imageCountAuto:true on wire, got: %s", string(rawAuto))
	}
}

func TestComicAutoNormalizeAndMergePreserveImageCountAuto(t *testing.T) {
	// 1. normalizeBatchDoc must keep ImageCountAuto=true and ImageCount=0 before planning (never clamp 0 -> 6/8).
	doc := &XHSBatchDoc{
		ID:           "batch_auto_norm",
		WorkflowKind: WorkflowKindNovelPromo,
		Persona:      PersonaProfile{DefaultImageCount: 8},
		Items: []BatchTopicItem{
			{ID: "ep_auto_pending", Topic: "自动页数待规划", ImageCount: 0, ImageCountAuto: true, Enabled: true},
			{
				ID:             "ep_auto_planned",
				Topic:          "自动页数已规划",
				ImageCount:     0,
				ImageCountAuto: true,
				Enabled:        true,
				PlanSlides:     []BatchSlidePlan{{Index: 0, Theme: "第一镜"}, {Index: 1, Theme: "第二镜"}, {Index: 2, Theme: "第三镜"}},
			},
			{ID: "ep_fixed", Topic: "固定页数", ImageCount: 0, ImageCountAuto: false, Enabled: true},
		},
	}
	normalizeBatchDoc(doc)

	if !doc.Items[0].ImageCountAuto || doc.Items[0].ImageCount != 0 {
		t.Fatalf("expected pending auto item preserved as ImageCountAuto=true, ImageCount=0; got %+v", doc.Items[0])
	}
	if !doc.Items[1].ImageCountAuto || doc.Items[1].ImageCount != 3 {
		t.Fatalf("expected planned auto item to sync ImageCount=3 while keeping ImageCountAuto=true; got %+v", doc.Items[1])
	}
	if doc.Items[2].ImageCountAuto || doc.Items[2].ImageCount != 8 {
		t.Fatalf("expected fixed item with 0 to clamp to default 8; got %+v", doc.Items[2])
	}

	// 2. MergeBatchTopicItems must preserve ImageCountAuto=true on both merged existing items and newly added items.
	existing := []BatchTopicItem{
		{ID: "ep_1", Topic: "第一集", ImageCount: 6, ImageCountAuto: false, Enabled: true, Status: "pending"},
	}
	incoming := []BatchTopicItem{
		{ID: "ep_1", Topic: "第一集", ImageCount: 0, ImageCountAuto: true, Enabled: true},
		{ID: "ep_2", Topic: "第二集自动", ImageCount: 0, ImageCountAuto: true, Enabled: true},
		{ID: "ep_3", Topic: "第三集固定", ImageCount: 5, ImageCountAuto: false, Enabled: true},
	}
	merged := MergeBatchTopicItems(existing, incoming, 6)
	if len(merged) != 3 {
		t.Fatalf("expected 3 merged items, got %d", len(merged))
	}
	if !merged[0].ImageCountAuto || merged[0].ImageCount != 0 {
		t.Fatalf("expected merged existing item switched to auto (0), got %+v", merged[0])
	}
	if !merged[1].ImageCountAuto || merged[1].ImageCount != 0 {
		t.Fatalf("expected new auto item kept at ImageCount=0, ImageCountAuto=true, got %+v", merged[1])
	}
	if merged[2].ImageCountAuto || merged[2].ImageCount != 5 {
		t.Fatalf("expected fixed item kept at ImageCount=5, ImageCountAuto=false, got %+v", merged[2])
	}
}

func TestComicAutoPlanNovelPromoSlidesAutoVsFixed(t *testing.T) {
	s, _ := setupTestServer(t, "http://127.0.0.1:1")

	var mu sync.Mutex
	var capturedSys, capturedUser string
	var nextReturnCount int

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/chat/completions") {
			http.NotFound(w, req)
			return
		}
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		mu.Lock()
		capturedSys, capturedUser = "", ""
		for _, m := range body.Messages {
			if m.Role == "system" {
				capturedSys = m.Content
			} else if m.Role == "user" {
				capturedUser = m.Content
			}
		}
		n := nextReturnCount
		mu.Unlock()

		slides := make([]BatchSlidePlan, n)
		for i := range slides {
			slides[i] = BatchSlidePlan{
				Index:        i,
				Role:         "body",
				VisualKind:   "comic_panel",
				Layout:       "SB-006",
				Title:        fmt.Sprintf("第%d幕", i+1),
				Theme:        fmt.Sprintf("雨夜客栈大厅里，沈砚拔剑指向门口的黑衣人，火光映照着第 %d 幕剑拔弩张的对峙瞬间。", i+1),
				CharacterIDs: []string{"char_1"},
			}
		}
		resp, _ := json.Marshal(map[string]any{"slides": slides})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": string(resp)}}},
		})
	}))
	defer mock.Close()

	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockauto",
			Name:    "MockAuto",
			Kind:    "openai",
			Purpose: "both",
			BaseURL: mock.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "txt", Label: "txt", Kind: "text"}},
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	r := s.xhsBatch()
	bible := &NovelBible{
		Title: "雨夜客栈",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "沈砚", RoleTag: "男主", Scope: "core", Appearance: "黑衣青年"},
		},
	}

	// Case 1: ImageCountAuto=true on a structured [画面] script with 5 shots -> auto picks 5 pages!
	fiveShotScript := strings.Join([]string{
		"[画面] 雨夜客栈大堂，油灯摇曳。",
		"[旁白] 暴雨拍打着木门。",
		"[画面] 沈砚按住剑柄抬头看去。",
		"沈砚：谁在外面？",
		"[画面] 木门轰然被踹开，冷风灌入。",
		"[旁白] 一道黑影跨过门槛。",
		"[画面] 客栈掌柜吓得缩到柜台后。",
		"客栈掌柜：各位好汉饶命！",
		"[画面] 沈砚抽剑出鞘，寒光映眼。",
		"沈砚：冲我来的，退后！",
	}, "\n")
	mu.Lock()
	nextReturnCount = 5
	mu.Unlock()
	bStructured := &XHSBatchDoc{
		ID:             "auto_structured",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyComicStoryboard,
		Persona:        PersonaProfile{DefaultImageCount: 8},
		VisualConfig:   BatchVisualConfig{Style1: "FA-002", Ratio: "3:4"},
		CopyConfig:     BatchCopyConfig{ModelRef: "mockauto:txt"},
		NovelBible:     bible,
		Items: []BatchTopicItem{{
			ID:             "ep_script",
			Topic:          "雨夜来客",
			SourceExcerpt:  fiveShotScript,
			ImageCount:     0,
			ImageCountAuto: true,
			Enabled:        true,
		}},
	}
	slides1, _, _, err := r.planNovelPromoSlidesWithDirection(context.Background(), bStructured, 0, "")
	if err != nil {
		t.Fatalf("Case 1 (structured script auto) failed: %v", err)
	}
	if len(slides1) != 5 {
		t.Fatalf("Case 1: expected 5 pages from 5-shot structured script, got %d", len(slides1))
	}
	mu.Lock()
	sys1 := capturedSys
	mu.Unlock()
	if !strings.Contains(sys1, "必须严格规划 5 页分镜") {
		t.Fatalf("Case 1: expected structured script auto to lock prompt to natural 5 pages, got:\n%s", sys1)
	}

	// Case 2: ImageCountAuto=true on unstructured prose -> prompt asks AI to pick count automatically
	// and preserves AI-chosen 9 slides (even though est = 6 and DefaultImageCount = 6), without cutting at 6!
	prose1440 := strings.Repeat("暴雨倾盆而下，客栈大厅的烛火被夜风吹得忽明忽暗，沈砚握紧腰间长剑盯着门口。", 40) // ~1440 runes => est=6, range 4~12
	mu.Lock()
	nextReturnCount = 9
	mu.Unlock()
	bAutoProse := &XHSBatchDoc{
		ID:             "auto_prose",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyComicStoryboard,
		Persona:        PersonaProfile{DefaultImageCount: 6},
		VisualConfig:   BatchVisualConfig{Style1: "FA-002", Ratio: "3:4"},
		CopyConfig:     BatchCopyConfig{ModelRef: "mockauto:txt"},
		NovelBible:     bible,
		Items: []BatchTopicItem{{
			ID:             "ep_prose",
			Topic:          "雨夜对峙",
			SourceExcerpt:  prose1440,
			Cliffhanger:    "门外亮起十余把火把",
			ImageCount:     0,
			ImageCountAuto: true,
			Enabled:        true,
		}},
	}
	slides2, _, _, err := r.planNovelPromoSlidesWithDirection(context.Background(), bAutoProse, 0, "")
	if err != nil {
		t.Fatalf("Case 2 (unstructured prose auto) failed: %v", err)
	}
	if len(slides2) != 9 {
		t.Fatalf("Case 2: expected AI-chosen 9 slides preserved without truncating at est=6, got %d", len(slides2))
	}
	mu.Lock()
	sys2, usr2 := capturedSys, capturedUser
	mu.Unlock()
	if !strings.Contains(sys2, "自主决定最合适的分镜页数") || !strings.Contains(sys2, "4~12 页（最多 20 页）") {
		t.Fatalf("Case 2: expected auto page count rule in sys prompt, got:\n%s", sys2)
	}
	if !strings.Contains(usr2, "【目标配图张数】自动（建议 4~12 张，由你按剧情节奏决定最终页数，画幅比例 3:4）") {
		t.Fatalf("Case 2: expected auto page count hint in user prompt, got:\n%s", usr2)
	}

	// Case 2b: Auto prose must NOT force-pad when AI chooses fewer slides (e.g., 4) even with Cliffhanger present.
	mu.Lock()
	nextReturnCount = 4
	mu.Unlock()
	slides2b, _, _, err := r.planNovelPromoSlidesWithDirection(context.Background(), bAutoProse, 0, "")
	if err != nil {
		t.Fatalf("Case 2b (auto prose no force-pad) failed: %v", err)
	}
	if len(slides2b) != 4 {
		t.Fatalf("Case 2b: expected AI-chosen 4 slides without force-padding cliffhanger, got %d", len(slides2b))
	}

	// Case 3: ImageCountAuto=false, ImageCount=4 -> enforces exact 4 pages (truncating LLM's 7 slides to 4).
	mu.Lock()
	nextReturnCount = 7
	mu.Unlock()
	bFixed := &XHSBatchDoc{
		ID:             "fixed_prose",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyComicStoryboard,
		Persona:        PersonaProfile{DefaultImageCount: 8},
		VisualConfig:   BatchVisualConfig{Style1: "FA-002", Ratio: "3:4"},
		CopyConfig:     BatchCopyConfig{ModelRef: "mockauto:txt"},
		NovelBible:     bible,
		Items: []BatchTopicItem{{
			ID:             "ep_fixed",
			Topic:          "固定四页测试",
			SourceExcerpt:  prose1440,
			ImageCount:     4,
			ImageCountAuto: false,
			Enabled:        true,
		}},
	}
	slides3, _, _, err := r.planNovelPromoSlidesWithDirection(context.Background(), bFixed, 0, "")
	if err != nil {
		t.Fatalf("Case 3 (fixed page count) failed: %v", err)
	}
	if len(slides3) != 4 {
		t.Fatalf("Case 3: expected exact 4 pages in fixed mode, got %d", len(slides3))
	}
	mu.Lock()
	sys3, usr3 := capturedSys, capturedUser
	mu.Unlock()
	if !strings.Contains(sys3, "必须严格规划 4 页分镜") || !strings.Contains(usr3, "【目标配图张数】4 张") {
		t.Fatalf("Case 3: expected fixed 4-page prompt, got sys=%q usr=%q", sys3, usr3)
	}

	// Case 4: StoryboardStrategy.TargetImageCount overrides ImageCountAuto=true.
	mu.Lock()
	nextReturnCount = 6
	mu.Unlock()
	bOverride := *bAutoProse
	bOverride.StoryboardStrategy = &StoryboardStrategy{TargetImageCount: 3}
	slides4, _, _, err := r.planNovelPromoSlidesWithDirection(context.Background(), &bOverride, 0, "")
	if err != nil {
		t.Fatalf("Case 4 (TargetImageCount override) failed: %v", err)
	}
	if len(slides4) != 3 {
		t.Fatalf("Case 4: expected TargetImageCount=3 to override ImageCountAuto, got %d", len(slides4))
	}

	// Case 5: PlanSingleTopic writes len(slides) to item.ImageCount while keeping ImageCountAuto=true.
	mu.Lock()
	nextReturnCount = 7
	mu.Unlock()
	bPersist := &XHSBatchDoc{
		ID:             "auto_persist",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyComicStoryboard,
		Status:         "idle",
		Persona:        PersonaProfile{DefaultImageCount: 6},
		VisualConfig:   BatchVisualConfig{Style1: "FA-002", Ratio: "3:4"},
		CopyConfig:     BatchCopyConfig{ModelRef: "mockauto:txt"},
		NovelBible:     bible,
		Items: []BatchTopicItem{{
			ID:             "ep_persist",
			Topic:          "落盘自动页数",
			SourceExcerpt:  prose1440,
			ImageCount:     0,
			ImageCountAuto: true,
			Enabled:        true,
			Status:         "pending",
		}},
	}
	if err := r.saveDocLocked(bPersist); err != nil {
		t.Fatal(err)
	}
	updated, err := r.PlanSingleTopic(context.Background(), bPersist.ID, "ep_persist")
	if err != nil {
		t.Fatalf("Case 5 (PlanSingleTopic auto sync) failed: %v", err)
	}
	if len(updated.Items) != 1 || len(updated.Items[0].PlanSlides) != 7 || updated.Items[0].ImageCount != 7 || !updated.Items[0].ImageCountAuto {
		t.Fatalf("Case 5: expected ImageCount=7 and ImageCountAuto=true after planning, got %+v", updated.Items[0])
	}
}

func TestComicAutoReplanAllAndStrategyOverrides(t *testing.T) {
	// (a) applyReplanInputs preserves ImageCountAuto in both directions.
	base := &XHSBatchDoc{
		ID:           "replan_inputs",
		WorkflowKind: WorkflowKindNovelPromo,
		Persona:      PersonaProfile{DefaultImageCount: 8},
		Items: []BatchTopicItem{
			{ID: "ep_1", Topic: "第一集", Enabled: true, ImageCount: 6, ImageCountAuto: false},
			{ID: "ep_2", Topic: "第二集", Enabled: true, ImageCount: 0, ImageCountAuto: true},
		},
	}
	wf := &XHSBatchDoc{
		ID:           "replan_inputs",
		WorkflowKind: WorkflowKindNovelPromo,
		Persona:      PersonaProfile{DefaultImageCount: 8},
		Items: []BatchTopicItem{
			{ID: "ep_1", Topic: "第一集", Enabled: true, ImageCount: 0, ImageCountAuto: true},
			{ID: "ep_2", Topic: "第二集", Enabled: true, ImageCount: 5, ImageCountAuto: false},
		},
	}
	if err := applyReplanInputs(base, wf, false); err != nil {
		t.Fatalf("applyReplanInputs failed: %v", err)
	}
	if !base.Items[0].ImageCountAuto || base.Items[0].ImageCount != 0 {
		t.Fatalf("expected ep_1 switched to auto (ImageCountAuto=true, ImageCount=0), got %+v", base.Items[0])
	}
	if base.Items[1].ImageCountAuto || base.Items[1].ImageCount != 5 {
		t.Fatalf("expected ep_2 switched to fixed (ImageCountAuto=false, ImageCount=5), got %+v", base.Items[1])
	}

	// (b) applyReplanStrategyOverrides clears ImageCountAuto when EpisodeCounts or TargetImageCount overrides ImageCount,
	//     and normalizeBatchDoc must NOT overwrite ImageCount back to len(PlanSlides).
	bStrat := &XHSBatchDoc{
		ID:           "replan_strat",
		WorkflowKind: WorkflowKindNovelPromo,
		Persona:      PersonaProfile{DefaultImageCount: 8},
		Items: []BatchTopicItem{
			{
				ID: "ep_a", Topic: "A", Enabled: true, ImageCount: 3, ImageCountAuto: true,
				PlanSlides: []BatchSlidePlan{{Index: 0, Theme: "1"}, {Index: 1, Theme: "2"}, {Index: 2, Theme: "3"}},
			},
			{
				ID: "ep_b", Topic: "B", Enabled: true, ImageCount: 3, ImageCountAuto: true,
				PlanSlides: []BatchSlidePlan{{Index: 0, Theme: "1"}, {Index: 1, Theme: "2"}, {Index: 2, Theme: "3"}},
			},
		},
	}
	applyReplanStrategyOverrides(bStrat, batchReplanRequest{
		EpisodeCounts:    map[string]int{"ep_a": 6},
		TargetImageCount: 4,
	})
	if bStrat.Items[0].ImageCountAuto || bStrat.Items[0].ImageCount != 6 {
		t.Fatalf("expected EpisodeCounts override to clear ImageCountAuto and keep 6 (not clobbered to 3), got %+v", bStrat.Items[0])
	}
	if bStrat.Items[1].ImageCountAuto || bStrat.Items[1].ImageCount != 4 {
		t.Fatalf("expected TargetImageCount override to clear ImageCountAuto and keep 4 (not clobbered to 3), got %+v", bStrat.Items[1])
	}

	// (c) replanAll succeeds for ImageCountAuto=true both when ImageCount==0 (pending) and when
	//     previously planned len(PlanSlides) differs from newly returned len(slides), and syncs ImageCount=len(slides).
	s, _ := setupTestServer(t, "http://127.0.0.1:1")
	var mu sync.Mutex
	nextSlides := 7
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/chat/completions") {
			http.NotFound(w, req)
			return
		}
		mu.Lock()
		n := nextSlides
		mu.Unlock()
		slides := make([]BatchSlidePlan, n)
		for i := range slides {
			slides[i] = BatchSlidePlan{
				Index:        i,
				Role:         "body",
				VisualKind:   "comic_panel",
				Layout:       "SB-006",
				Title:        fmt.Sprintf("第%d镜", i+1),
				Theme:        fmt.Sprintf("夜风吹过庭院，沈砚提灯前行并在石阶前发现第 %d 处暗记线索。", i+1),
				CharacterIDs: []string{"char_1"},
			}
		}
		resp, _ := json.Marshal(map[string]any{"slides": slides})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": string(resp)}}},
		})
	}))
	defer mock.Close()

	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockreplanauto",
			Name:    "MockReplanAuto",
			Kind:    "openai",
			Purpose: "both",
			BaseURL: mock.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "txt", Label: "txt", Kind: "text"}},
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	r := s.xhsBatch()
	prose := strings.Repeat("夜风掠过青石庭院，沈砚手持铜灯缓步前行，石阶缝隙里隐约透出一道暗红刻痕。", 30)
	doc := &XHSBatchDoc{
		ID:             "replan_auto_e2e",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyComicStoryboard,
		Status:         "paused_plan_review",
		Persona:        PersonaProfile{DefaultImageCount: 6},
		VisualConfig:   BatchVisualConfig{Style1: "FA-002", Ratio: "3:4"},
		CopyConfig:     BatchCopyConfig{ModelRef: "mockreplanauto:txt"},
		NovelBible: &NovelBible{
			Title:      "夜庭线索",
			Characters: []NovelCharacter{{ID: "char_1", Name: "沈砚", RoleTag: "男主", Scope: "core", Appearance: "黑衣青年"}},
		},
		Items: []BatchTopicItem{
			{
				ID:             "ep_pending_auto",
				Topic:          "待规划自动集",
				SourceExcerpt:  prose,
				ImageCount:     0,
				ImageCountAuto: true,
				Enabled:        true,
				Status:         "pending",
			},
			{
				ID:             "ep_planned_auto",
				Topic:          "已规划自动集",
				SourceExcerpt:  prose,
				ImageCount:     3,
				ImageCountAuto: true,
				Enabled:        true,
				Status:         "plan_ready",
				PlanSlides:     []BatchSlidePlan{{Index: 0, Theme: "旧1"}, {Index: 1, Theme: "旧2"}, {Index: 2, Theme: "旧3"}},
			},
		},
	}
	if err := r.saveDocLocked(doc); err != nil {
		t.Fatal(err)
	}

	got, err := r.replanAll(context.Background(), doc.ID, batchReplanRequest{
		UpdatedAt: doc.UpdatedAt,
		RequestID: "req_auto_1",
	})
	if err != nil {
		t.Fatalf("replanAll with ImageCountAuto=true failed: %v", err)
	}
	for i, it := range got.Items {
		if !it.ImageCountAuto || it.ImageCount != 7 || len(it.PlanSlides) != 7 {
			t.Fatalf("item %d: expected ImageCountAuto=true, ImageCount=7, len(PlanSlides)=7; got auto=%v count=%d slides=%d",
				i, it.ImageCountAuto, it.ImageCount, len(it.PlanSlides))
		}
	}

	// (d) replanAll with EpisodeCounts override clears ImageCountAuto=false and enforces exact count.
	mu.Lock()
	nextSlides = 9 // LLM returns 9, fixed override of 5 must truncate cleanly to 5
	mu.Unlock()
	got2, err := r.replanAll(context.Background(), doc.ID, batchReplanRequest{
		UpdatedAt:     got.UpdatedAt,
		RequestID:     "req_override_1",
		EpisodeCounts: map[string]int{"ep_pending_auto": 5},
	})
	if err != nil {
		t.Fatalf("replanAll with EpisodeCounts override failed: %v", err)
	}
	if got2.Items[0].ImageCountAuto || got2.Items[0].ImageCount != 5 || len(got2.Items[0].PlanSlides) != 5 {
		t.Fatalf("ep_pending_auto: expected fixed count 5 (ImageCountAuto=false), got auto=%v count=%d slides=%d",
			got2.Items[0].ImageCountAuto, got2.Items[0].ImageCount, len(got2.Items[0].PlanSlides))
	}
	if !got2.Items[1].ImageCountAuto || got2.Items[1].ImageCount != 9 || len(got2.Items[1].PlanSlides) != 9 {
		t.Fatalf("ep_planned_auto: expected auto mode preserved with 9 slides, got auto=%v count=%d slides=%d",
			got2.Items[1].ImageCountAuto, got2.Items[1].ImageCount, len(got2.Items[1].PlanSlides))
	}
}
