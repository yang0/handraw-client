package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/settings"
)

const flashbackScript = `[画面] 深夜宫殿，公主向后退。
[旁白] 父王坠马被踩死那年，我十一岁。
[画面] 宫门打开，守将持戟。
守将：谁敢再进一步？`

func TestNovelScriptEventAndLettering(t *testing.T) {
	for src, want := range map[string]string{
		"父王坠马被踩死那年，我十一岁。":       "父王坠马被踩死",
		"十一岁那年，父王游猎坠马，被惊马踩踏而死。": "父王游猎坠马，被惊马踩踏而死",
		"母亲离开渔港的那年，我才九岁。":       "母亲离开渔港",
		"我十一岁那年，父亲从船上跳进江里。":     "父亲从船上跳进江里",
		"我十一岁。": "我十一岁",
	} {
		if got := narrationFocus(src); got != want {
			t.Errorf("%q: got %q, want %q", src, got, want)
		}
	}
	sc := parseNovelScript(flashbackScript, 2)
	if strings.Contains(sc.planningText(), "深夜宫殿") || !strings.Contains(sc.planningText(), "〔P1〕父王坠马被踩死那年，我十一岁。") {
		t.Fatal(sc.planningText())
	}

	b := &XHSBatchDoc{WorkflowKind: WorkflowKindNovelPromo, VisualConfig: BatchVisualConfig{IPRefMode: IPRefModeAll, ComicNarration: boolPtr(true)},
		NovelBible: NormalizeNovelBible(&NovelBible{Characters: []NovelCharacter{
			{ID: "lead", Name: "公主", Appearance: "白色宫装", RefSpecs: []generateItemRef{{Path: "lead.png"}}},
			{ID: "father", Name: "皇帝", Appearance: "金色猎装", RefSpecs: []generateItemRef{{Path: "father.png"}}},
		}})}
	it := BatchTopicItem{SourceExcerpt: flashbackScript, PlanSlides: []BatchSlidePlan{
		{Role: "cover", Theme: "夜色中的宫殿"}, {Index: 1, Theme: "宫门前的守将"},
	}}
	first := buildSlideGenerateItem(b, it, 0, "")
	if !strings.Contains(first.Theme, orderedComicLetteringGuide) || !strings.Contains(first.Theme, "旁白：「父王坠马被踩死那年，我十一岁。」") || !first.orderedComicText || first.Extra != "" || len(first.Refs) > 0 {
		t.Fatalf("%+v", first)
	}
	second := buildSlideGenerateItem(b, it, 1, "")
	if strings.Contains(second.Theme+second.Extra, "坠马") || strings.Contains(first.Theme+first.Extra, "守将") {
		t.Fatal("cross-page leakage")
	}
	it.PlanSlides[0].CharacterIDs = []string{"father"}
	it.PlanSlides[0].ComicNarration = boolPtr(false)
	muted := buildSlideGenerateItem(b, it, 0, "")
	if muted.ComicNarration || !strings.Contains(muted.Theme, "脱离马鞍") || strings.Contains(muted.Extra, "十一岁") || len(muted.Refs) != 1 || muted.Refs[0] != "father.png" {
		t.Fatalf("%+v", muted)
	}
	it.PlanSlides[0].CharacterIDs = nil
	it.SourceExcerpt = "普通的未分镜小说"
	legacy := buildSlideGenerateItem(b, it, 0, "")
	if len(legacy.Refs) != 1 || legacy.Refs[0] != "lead.png" || strings.Contains(legacy.Theme, eventMarker) {
		t.Fatalf("%+v", legacy)
	}
}

func TestNovelScriptDelegatesVisualsToImageModel(t *testing.T) {
	s, _ := setupTestServer(t, "http://127.0.0.1:1")
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		n := calls.Add(1)
		var all string
		for _, msg := range body.Messages {
			all += msg.Content
		}
		if !strings.Contains(all, "〔P1〕父王坠马被踩死那年，我十一岁。") || strings.Contains(all, "错误钩子") ||
			strings.Contains(all, "深夜宫殿") || strings.Contains(all, "必画事件") || strings.Contains(all, "画面纠偏") ||
			strings.Contains(all, "具体情境动作") || strings.Contains(all, "脱离马鞍") {
			t.Errorf("unexpected planning request %d", n)
		}
		reply := `{"slides":[{"theme":"深夜皇宫，宫装少女站在殿门后。","layout":"SB-006"},{"layout":"SB-003"}]}`
		if n == 2 {
			reply = `{"slide":{"layout":"SB-007","role":"body"}}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}}})
	}))
	defer mock.Close()
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{ID: "flashmock", Name: "flashmock", Kind: "openai", Purpose: "both", BaseURL: mock.URL + "/v1", Enabled: true, Models: []settings.Model{{ID: "text", Label: "text", Kind: "text"}}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b := &XHSBatchDoc{ID: "flash", WorkflowKind: WorkflowKindNovelPromo, FormatStrategy: FormatStrategyComicStoryboard, VisualConfig: BatchVisualConfig{Style1: "FA-002"}, CopyConfig: BatchCopyConfig{ModelRef: "flashmock:text"},
		Items: []BatchTopicItem{{ID: "ep", Topic: "回忆", OpeningHook: "错误钩子", SourceExcerpt: flashbackScript, ImageCount: 2, PlanSlides: []BatchSlidePlan{{Theme: "宫殿"}, {Index: 1, Theme: "守将"}}}}}
	r := s.xhsBatch()
	ctx := context.Background()
	slides, _, _, err := r.planNovelPromoSlides(ctx, b, 0)
	if err != nil || len(slides) != 2 || slides[0].Theme != "父王坠马被踩死那年，我十一岁。" || !strings.Contains(slides[1].Theme, "谁敢再进一步") || calls.Load() != 1 {
		t.Fatalf("plan %+v %v %d", slides, err, calls.Load())
	}
	sl, err := r.planSingleNovelPromoSlide(ctx, b, 0, 0, PlanSingleSlideOptions{})
	if err != nil || sl.Theme != slides[0].Theme || calls.Load() != 2 {
		t.Fatalf("single %+v %v", sl, err)
	}
	preview := doReq(t, s.Handler(), s.Token, http.MethodPost, "/api/prompt", map[string]any{"theme": "宫殿", "comicNarration": true, "novelPage": novelPageCopy{Source: flashbackScript, Count: 2, Slide: b.Items[0].PlanSlides[0]}})
	var res struct {
		Result prompt.Result `json:"result"`
	}
	wantPreview := s.Rules().ComicNarrationInstruction + "\n\n主题：" + orderedComicLetteringGuide + "\n旁白：「父王坠马被踩死那年，我十一岁。」\n\n按顺序显示主题中的文字。"
	if err := json.Unmarshal(preview.Body.Bytes(), &res); err != nil || res.Result.Primary != wantPreview {
		t.Fatalf("preview: got %q, want %q", res.Result.Primary, wantPreview)
	}
}
