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
	if !strings.Contains(sc.visualBrief(-1), "P1 必画事件｜父王坠马被踩死") || sc.visualBrief(1) != "" {
		t.Fatal(sc.visualBrief(-1))
	}
	for _, line := range []string{"[旁白] 我差点坠马。", "[旁白] 如果将军坠马了呢？", "[对白] 守将：听说有人坠马了。", "[SFX] 马蹄声"} {
		if m := parseNovelScript(line, 1).missingVisuals([]BatchSlidePlan{{Theme: "守将蹙眉"}}, 0); m != "" {
			t.Errorf("%s: %s", line, m)
		}
	}
	if m := sc.missingVisuals([]BatchSlidePlan{{Theme: "黄昏猎场，皇帝失衡跌落马背。"}}, 0); !strings.Contains(m, "踩踏") || strings.Contains(m, "脱离马鞍") {
		t.Fatal(m)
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
	if strings.Contains(first.Theme, "宫殿") || !strings.HasPrefix(first.Theme, eventMarker+"父王坠马被踩死") || !strings.Contains(first.Theme, "脱离马鞍") || !strings.Contains(first.Theme, "踩踏动作") || strings.Contains(first.Theme, "十一岁") || strings.Contains(first.Extra, "公主") || len(first.Refs) > 0 || !strings.Contains(first.Extra, "旁白框：「父王坠马被踩死那年，我十一岁。」") {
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

func TestNovelScriptVisualRepair(t *testing.T) {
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
		if !strings.Contains(all, "P1 必画事件｜父王坠马被踩死") || strings.Contains(all, "错误钩子") || (n%2 == 0) != strings.Contains(all, "画面纠偏") {
			t.Errorf("unexpected event brief or repair on request %d", n)
		}
		theme := "深夜皇宫，宫装少女站在殿门后。"
		if n == 2 || n == 4 {
			theme = "清晨猎场，金袍皇帝被惊马掀得离鞍摔落，身后奔马的前蹄落向倒地的皇帝，侍卫勒缰。"
		}
		reply := `{"slides":[{"theme":"` + theme + `","layout":"SB-006"},{"theme":"宫门前，守将举戟。"}]}`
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
	if err != nil || len(slides) != 2 || !strings.Contains(slides[0].Theme, "离鞍") || calls.Load() != 2 {
		t.Fatalf("plan %+v %v %d", slides, err, calls.Load())
	}
	sl, err := r.planSingleNovelPromoSlide(ctx, b, 0, 0, PlanSingleSlideOptions{})
	if err != nil || !strings.Contains(sl.Theme, "离鞍") || calls.Load() != 4 {
		t.Fatalf("single %+v %v", sl, err)
	}
	if _, err = r.planSingleNovelPromoSlide(ctx, b, 0, 0, PlanSingleSlideOptions{}); err == nil || !strings.Contains(err.Error(), "踩踏") || calls.Load() != 6 {
		t.Fatalf("invalid shot accepted: %v", err)
	}
	if _, _, _, err = r.planNovelPromoSlides(ctx, b, 0); err == nil || !strings.Contains(err.Error(), "第1页") || calls.Load() != 8 {
		t.Fatalf("invalid plan accepted: %v", err)
	}
	preview := doReq(t, s.Handler(), s.Token, http.MethodPost, "/api/prompt", map[string]any{"theme": "宫殿", "comicNarration": true, "novelPage": novelPageCopy{Source: flashbackScript, Count: 2, Slide: b.Items[0].PlanSlides[0]}})
	var res struct {
		Result prompt.Result `json:"result"`
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &res); err != nil || strings.Count(res.Result.Primary, eventMarker) != 1 || !strings.Contains(res.Result.Primary, "脱离马鞍") || !strings.Contains(res.Result.Primary, "踩踏动作") {
		t.Fatalf("preview: %s", preview.Body.String())
	}
}
