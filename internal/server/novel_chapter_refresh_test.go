package server

import (
	"net/http"
	"testing"
)

func TestNovelChapterRefresh(t *testing.T) {
	s, _ := setupTestServer(t, "http://127.0.0.1:1")
	r, h := s.xhsBatch(), s.Handler()
	original := "[画面] 门前\n[旁白] 天黑了。\n[画面] 院子\n小林：回去吧。"
	b := &XHSBatchDoc{ID: "chapter", WorkflowKind: WorkflowKindNovelPromo, CanvasID: "saved", NodeID: "director", Status: "completed", StyleStrategy: "single",
		VisualConfig: BatchVisualConfig{ComicNarration: boolPtr(false), ComicBubble: boolPtr(false), Mode: "pure-image"},
		NovelBible:   &NovelBible{ID: "kit", Characters: []NovelCharacter{{ID: "lin", Name: "小林"}}},
		Items: []BatchTopicItem{{ID: "ep", Enabled: true, Topic: "山顶", ImageCount: 2, Status: "done", SourceExcerpt: original, ResolvedStyle: "old",
			PlanSlides: []BatchSlidePlan{{Theme: "天黑了。", ImageID: "old", Layout: "SB-006", PromptOverride: "手改提示词", ComicBubble: boolPtr(false)},
				{Index: 1, Theme: "自定义主题", CharacterLooks: map[string]string{"lin": "night"}}}}}}
	if err := r.saveDocLocked(b); err != nil {
		t.Fatal(err)
	}
	vc := b.VisualConfig
	if vc.Mode != "graphic-text" || !vc.ComicGraphicText || !*vc.ComicNarration || !*vc.ComicBubble {
		t.Fatalf("director text defaults: %+v", vc)
	}
	post := func(in chapterRefreshRequest, code int) {
		t.Helper()
		res := doReq(t, h, s.Token, http.MethodPatch, "/api/canvas/batch/chapter/chapter", in)
		if res.Code != code {
			t.Fatalf("got %d: %s", res.Code, res.Body.String())
		}
	}
	source := "[画面] 门前\n[旁白] 天亮了。\n[画面] 院子\n小林：出发吧。\n[SFX] 咚！"
	in := chapterRefreshRequest{CanvasID: b.CanvasID, NodeID: b.NodeID, TopicID: "ep", Source: &source, UpdatedAt: b.UpdatedAt}
	wrong := in
	wrong.CanvasID = "other"
	post(wrong, 409)
	key := novelVideoTimelineDocID(b.ID, in.TopicID)
	scriptMediaRunning.Store(key, true)
	post(in, 409)
	scriptMediaRunning.Delete(key)
	finish := r.trackSingleOpLocked(b.ID)
	post(in, 409)
	finish()
	post(in, 200)
	post(in, 409)
	got, err := r.loadDoc(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	it := got.Items[0]
	first, second := it.PlanSlides[0], it.PlanSlides[1]
	if it.SourceExcerpt != source || first.Theme != "天亮了。" || first.ImageID != "old" || first.PromptOverride != "手改提示词" || first.Layout != "SB-006" || first.ComicBubble == nil || *first.ComicBubble || second.Theme != "自定义主题" || second.CharacterLooks["lin"] != "night" || len(second.OnScreenDialogues) != 1 || second.OnScreenDialogues[0].CharacterID != "lin" || len(second.OnScreenSFX) != 1 {
		t.Fatalf("unexpected slides: %+v", it)
	}
	in.Source = nil
	in.UpdatedAt = got.UpdatedAt
	in.Bible = &NovelBible{ID: "kit", Style: "FH-031", Characters: []NovelCharacter{{ID: "lin", Name: "小林", VoicePrompt: "沉稳", RefSpecs: []generateItemRef{{Path: "new.png"}}}}}
	post(in, 200)
	got, err = r.loadDoc(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	ch := got.NovelBible.Characters[0]
	if got.Status != "completed" || got.Items[0].SourceExcerpt != source || got.Items[0].PlanSlides[0].ImageID != "old" || got.Items[0].ResolvedStyle != "FH-031" || got.VisualConfig.Style1 != "FH-031" || ch.VoicePrompt != "沉稳" || len(ch.RefSpecs) == 0 || ch.RefSpecs[0].Path != "new.png" {
		t.Fatalf("unexpected assets: %+v, %+v", ch, got.Items[0])
	}
}

func TestNovelDirectorStyleSwitchPreservesShots(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	r := s.xhsBatch()
	b := &XHSBatchDoc{ID: "chapter", WorkflowKind: WorkflowKindNovelPromo, Status: "completed",
		NovelBible: &NovelBible{Style: "old"},
		Items: []BatchTopicItem{{ID: "ep", Enabled: true, Topic: "渡口", Status: "done", StyleOverride: "old", ResolvedStyle: "old",
			PlanSlides: []BatchSlidePlan{{Theme: "船来了。", ImageID: "original", PromptOverride: "手动提示词"}}}}}
	if err := r.saveDocLocked(b); err != nil {
		t.Fatal(err)
	}
	res := doReq(t, s.Handler(), s.Token, http.MethodPatch, "/api/canvas/batch/chapter/items", map[string]string{"novelStyle": "MY-S-003"})
	if res.Code != http.StatusOK {
		t.Fatal(res.Body.String())
	}
	got, err := r.loadDoc(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	it := got.Items[0]
	if got.NovelBible.Style != "MY-S-003" || got.VisualConfig.Style1 != "MY-S-003" || it.ResolvedStyle != "MY-S-003" || it.StyleOverride != "" {
		t.Fatal("redraw is still using the old style")
	}
	if it.Status != "done" || it.PlanSlides[0].ImageID != "original" || it.PlanSlides[0].PromptOverride != "手动提示词" {
		t.Fatal("switching style changed the storyboard or its output")
	}
}
