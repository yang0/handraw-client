package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/store"
)

const letteringFixture = `# 回执
## 场1 内 · 办事大厅 · 傍晚
人物：
林遥（我；浅色风衣）
场景：台面上有一台打印机。
[画面] 林遥把回执拍在桌上。
[旁白] 我等了三个小时。
[SFX] 啪！（手拍桌子）
我：看清楚，十六点五十二分。
办事员（压低声音）：你确定？
[旁白] 他的手在发抖。
[画面] 打印机吐出纸条。
【音效】滋啦。
办事员：你确定？`

func TestNovelScriptLettering(t *testing.T) {
	sc := parseNovelScript(letteringFixture, 2)
	if len(sc.pages) != 2 || !strings.Contains(sc.annotated, "〔P2〕[画面] 打印机") {
		t.Fatalf("script page mapping: %+v", sc)
	}
	sl := BatchSlidePlan{OnScreenSFX: []string{"模型虚构音效"}}
	sc.bindSlide(&sl, 0, map[string]string{"林遥": "lead"})
	if len(sl.OnScreenDialogues) != 2 || sl.OnScreenDialogues[0].CharacterID != "lead" || sl.OnScreenDialogues[1].CharacterName != "办事员" ||
		len(sl.OnScreenSFX) != 1 || !strings.Contains(sl.OnScreenSFX[0], "啪！") {
		t.Fatalf("wrong voices or sound cues: %+v", sl)
	}
	page := novelPageCopy{Source: letteringFixture, Count: 1}
	all, n, b := page.instruction(true, true)
	if !n || !b || strings.Count(all, "你确定？") != 2 || strings.Count(all, "滋啦。") != 1 || strings.Index(all, "啪！") >= strings.Index(all, "看清楚") {
		t.Fatalf("merged shots must retain dialogue order and repetitions: %s", all)
	}
	narr, n, b := page.instruction(true, false)
	if !n || b || !strings.Contains(narr, "他的手在发抖。") || strings.Contains(narr, "看清楚") || strings.Contains(narr, "啪！") {
		t.Fatal(narr)
	}
	dlg, n, b := page.instruction(false, true)
	if n || !b || strings.Contains(dlg, "文字参与构图") || !strings.Contains(dlg, "看清楚") || strings.Contains(dlg, "他的手在发抖。") {
		t.Fatal(dlg)
	}
	page.Count, page.Slide.Index = 4, 1
	blank, n, b := page.instruction(true, true)
	if n || b || !strings.Contains(blank, "无字剧情画面") || strings.Contains(blank, "文字参与构图") {
		t.Fatal(blank)
	}
	page.Source = "普通小说细纲，在大雨中奔跑。"
	page.Slide = sl
	legacy, _, _ := page.instruction(true, true)
	if !strings.Contains(legacy, "看清楚") || !strings.Contains(legacy, "啪！") || strings.Contains(legacy, "手拍桌子") {
		t.Fatal(legacy)
	}
}

func TestNovelScriptReferenceKeys(t *testing.T) {
	raw := "图型：对角切割。画幅：3:4\n\n" + prompt.ComicTextBlock("我听见门响了。\n音效字：「砰！」") + "\n\n图文后缀"
	keys := comicReferenceKeys([]RunRefMeta{{Label: "阿青", Note: "跑过长廊"}, {Label: "小林", Note: "推开殿门"}})
	bound := withComicReferences(raw, keys)
	if !strings.Contains(bound, "图1=阿青、图2=小林\n\n主题：") || strings.Contains(bound, "长廊") || strings.Contains(bound, "殿门") || !strings.HasSuffix(bound, "图文后缀") {
		t.Fatal(bound)
	}
	if withComicReferences(bound, keys) != bound || withComicReferences(bound, "") != raw {
		t.Fatal("reference mapping changed the original prompt on retry")
	}
}

func TestNovelScriptPromptOverrideKeepsCast(t *testing.T) {
	b := &XHSBatchDoc{WorkflowKind: WorkflowKindNovelPromo, VisualConfig: BatchVisualConfig{IPRefMode: IPRefModeAll},
		NovelBible: NormalizeNovelBible(&NovelBible{Characters: []NovelCharacter{
			{ID: "lin", Name: "林遥", Appearance: "浅色风衣", RefSpecs: []generateItemRef{{Path: "lin.png"}}},
		}})}
	it := BatchTopicItem{SourceExcerpt: letteringFixture, PlanSlides: []BatchSlidePlan{
		{Theme: "拍下回执", CharacterIDs: []string{"lin"}, PromptOverride: "窗口特写"},
	}}
	item := buildSlideGenerateItem(b, it, 0, "")
	it.PlanSlides[0].PromptOverride = ""
	auto := buildSlideGenerateItem(b, it, 0, "")
	if !auto.orderedComicText || len(auto.Refs) != 1 || auto.Extra != "" || strings.Contains(auto.Theme, "拍下回执") || strings.Contains(auto.Theme, "浅色风衣") {
		t.Fatalf("visual details leaked into lettering or reference lost: %+v", auto)
	}
	if !item.customSlidePrompt || item.Theme != "窗口特写" || len(item.Refs) != 1 || item.Refs[0] != "lin.png" || !strings.Contains(item.Extra, "浅色风衣") || strings.Contains(item.Extra, "三个小时") {
		t.Fatalf("wrong prompt or cast binding: %+v", item)
	}
}

func TestNovelScriptPreviewAndGeneration(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	layouts := `[{"id":"SB-002","category":"comic-storyboard","name":"四格","prompt_zh":"四格漫画。"}]`
	if err := os.WriteFile(filepath.Join(srv.PackDir, "references", "layouts.json"), []byte(layouts), 0644); err != nil {
		t.Fatal(err)
	}
	pack, err := resources.Load(srv.PackDir)
	if err != nil {
		t.Fatal(err)
	}
	resources.SetCurrent(pack)
	setupMockOpenAIForBatch(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r := srv.xhsBatch()
	r.pollInterval = 25 * time.Millisecond
	srv.Jobs.Start(ctx, 2)
	r.SetParentContext(ctx)
	doc := XHSBatchDoc{
		ID: "batch_lettering", WorkflowKind: WorkflowKindNovelPromo, Status: "paused_plan_review",
		FormatStrategy: FormatStrategyComicStoryboard,
		VisualConfig:   BatchVisualConfig{Style1: "FA-002", Layout: "SB-002", ModelRef: "mockxhs:img-1", ComicNarration: boolPtr(true), Mode: "graphic-text"},
		CopyConfig:     BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mockxhs:txt-1"},
		Items: []BatchTopicItem{{
			ID: "ep", Topic: "回执", SourceExcerpt: letteringFixture, Enabled: true, Status: "plan_ready", ImageCount: 2,
			PlanSlides: []BatchSlidePlan{
				{Index: 0, Role: "cover", VisualKind: "comic_panel", Layout: "SB-002", Theme: "傍晚大厅，林遥拍下回执。", OnScreenSFX: []string{"旧稿声"}},
				{Index: 1, Role: "body", Layout: "SB-002", Theme: "柜台上的打印机吐出纸条。"},
			},
		}},
	}
	planned, _, _, err := r.planNovelPromoSlides(ctx, &doc, 0)
	if err != nil || len(planned) != 2 || len(planned[0].OnScreenDialogues) != 2 || len(planned[1].OnScreenSFX) != 1 || planned[0].Role == "cover" {
		t.Fatalf("full plan did not preserve the script: %+v (%v)", planned, err)
	}
	doc.Items[0].PlanSlides[0].ComicNarration = boolPtr(false)
	replanned, err := r.planSingleNovelPromoSlide(ctx, &doc, 0, 0, PlanSingleSlideOptions{})
	if err != nil || replanned.ComicNarration == nil || *replanned.ComicNarration || len(replanned.OnScreenDialogues) != 2 || replanned.OnScreenDialogues[0].CharacterName != "林遥" {
		t.Fatalf("single plan lost page settings or script: %+v (%v)", replanned, err)
	}
	doc.Items[0].PlanSlides[0].ComicNarration = nil
	first := buildSlideGenerateItem(&doc, doc.Items[0], 0, "")
	if first.Mode != "pure-image" || !first.SuppressGraphicTextSuffix || strings.Contains(first.Theme, "封面") {
		t.Fatalf("%+v", first)
	}
	doc.VisualConfig.ComicGraphicText = true
	if on := buildSlideGenerateItem(&doc, doc.Items[0], 0, ""); on.Mode != "graphic-text" || on.SuppressGraphicTextSuffix || !strings.Contains(on.Theme, "啪！") || on.Extra != "" {
		t.Fatalf("%+v", on)
	}
	r.mu.Lock()
	err = r.saveDocLocked(&doc)
	r.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	preview := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"mode": "graphic-text", "style": "FA-002", "theme": doc.Items[0].PlanSlides[0].Theme, "layout": "SB-002", "comicNarration": true, "comicBubble": true,
		"suppressGraphicTextSuffix": false, "novelPage": novelPageCopy{Source: letteringFixture, Count: 2, Slide: doc.Items[0].PlanSlides[0]},
	})
	check := func(body string) {
		t.Helper()
		theme := "主题：我等了三个小时。\n音效字：「啪！」\n对白气泡（指向林遥）：「看清楚，十六点五十二分。」\n对白气泡（指向办事员）：「你确定？」\n他的手在发抖。\n\n按顺序显示主题中的文字。"
		suffix := srv.Rules().GraphicTextSuffix
		if !strings.HasSuffix(body, theme+"\n\n"+suffix) || strings.Count(body, "按顺序显示主题中的文字。") != 1 || strings.Count(body, suffix) != 1 {
			t.Fatalf("wrong comic text order or suffix: %s", body)
		}
		last := -1
		for _, part := range []string{"图型：", "排版要求：", "风格名称：", "主题：我等了"} {
			if pos := strings.Index(body, part); pos <= last {
				t.Fatalf("wrong position of %q in %s", part, body)
			} else {
				last = pos
			}
		}
		for _, word := range []string{eventMarker, "旁白：", "拍下回执", "本页必须画出的文字", "画面可服务", "旁白框", "滋啦", "旧稿声", "压低声音", "手拍桌子", "[旁白]", "[SFX]", "封面主卡", "悬念封面"} {
			if strings.Contains(body, word) {
				t.Fatalf("unexpected %q in %s", word, body)
			}
		}
	}
	var response struct {
		Result         prompt.Result `json:"result"`
		EditablePrompt string        `json:"editablePrompt"`
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	check(response.EditablePrompt)
	check(response.Result.Primary)
	check(response.Result.Zh)
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+doc.ID+"/items/ep/run", map[string]any{"redraw": false})
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	done := waitForBatchStatus(t, srv, doc.ID, "completed")
	for i, sl := range done.Items[0].PlanSlides {
		im, err := srv.DB.GetImage(sl.ImageID)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			check(im.Prompt)
		} else if strings.Contains(im.Prompt, "三个小时") || !strings.Contains(im.Prompt, "滋啦。") || !strings.Contains(im.Prompt, "你确定？") {
			t.Fatal(im.Prompt)
		}
	}
	redrawn, err := r.GenerateSingleSlide(ctx, doc.ID, "ep", 0)
	if err != nil {
		t.Fatal(err)
	}
	img, ok := redrawn["image"].(store.Image)
	if !ok {
		t.Fatalf("missing redraw: %T", redrawn["image"])
	}
	check(img.Prompt)

	// Use the same PATCH + single-generation endpoints as the review card.
	const edited = "夕阳下的窗口，浅色风衣的林遥举起回执。只画倒影，不加字。"
	patch := func(value string) {
		t.Helper()
		current, err := r.loadDoc(doc.ID)
		if err != nil {
			t.Fatal(err)
		}
		current.Items[0].PlanSlides[0].PromptOverride = value
		rr := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+doc.ID+"/items", map[string]any{"items": current.Items})
		if rr.Code != http.StatusOK {
			t.Fatal(rr.Body.String())
		}
	}
	patch(edited)
	rr = doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+doc.ID+"/items/ep/slides/0/generate", map[string]any{})
	var reply struct {
		Image store.Image `json:"image"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &reply); err != nil || reply.Image.Prompt != edited {
		t.Fatalf("expected exact edited prompt, got %q (status %d, %v)", reply.Image.Prompt, rr.Code, err)
	}
	saved, err := r.loadDoc(doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	it := saved.Items[0]
	if it.PlanSlides[0].Theme != doc.Items[0].PlanSlides[0].Theme || it.SourceExcerpt != letteringFixture ||
		it.PlanSlides[0].PromptOverride != edited || it.PlanSlides[1].PromptOverride != "" || it.PlanSlides[1].ImageID != done.Items[0].PlanSlides[1].ImageID {
		t.Fatal("prompt edit changed the script, theme or a neighboring slide")
	}
	patch("")
	restored, err := r.GenerateSingleSlide(ctx, doc.ID, "ep", 0)
	if err != nil {
		t.Fatal(err)
	}
	check(restored["image"].(store.Image).Prompt)

	// Editing just the theme should still compose the style, layout and suffix.
	const revised = "天快亮时，窗口终于开了。\n音效字：「咔哒！」"
	current, err := r.loadDoc(doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	sl := &current.Items[0].PlanSlides[0]
	sl.Theme, sl.ThemeEdited = revised, true
	rr = doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+doc.ID+"/items", map[string]any{"items": current.Items})
	if rr.Code != http.StatusOK {
		t.Fatal(rr.Body.String())
	}
	current, err = r.loadDoc(doc.ID)
	if err != nil || !current.Items[0].PlanSlides[0].ThemeEdited || current.Items[0].SourceExcerpt != letteringFixture || current.Items[0].PlanSlides[1].ThemeEdited {
		t.Fatalf("review edit did not stay local to the slide: %v", err)
	}
	verify := func(value string) {
		t.Helper()
		if !strings.Contains(value, "主题："+revised+"\n\n按顺序显示主题中的文字。") || strings.Contains(value, "三个小时") || strings.Contains(value, "十六点") || !strings.HasSuffix(value, srv.Rules().GraphicTextSuffix) {
			t.Fatalf("unexpected prompt after editing theme: %s", value)
		}
	}
	preview = doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"mode": "graphic-text", "style": "FA-002", "theme": revised, "layout": "SB-002", "comicNarration": true, "comicBubble": true,
		"novelPage": novelPageCopy{Source: letteringFixture, Count: 2, Slide: current.Items[0].PlanSlides[0]},
	})
	response.EditablePrompt = ""
	if err := json.Unmarshal(preview.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	verify(response.EditablePrompt)
	rr = doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+doc.ID+"/items/ep/slides/0/generate", map[string]any{})
	reply.Image = store.Image{}
	if err := json.Unmarshal(rr.Body.Bytes(), &reply); err != nil || rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	verify(reply.Image.Prompt)
	patch(edited)
	manual, err := r.GenerateSingleSlide(ctx, doc.ID, "ep", 0)
	if err != nil || manual["image"].(store.Image).Prompt != edited {
		t.Fatalf("manual prompt did not take precedence: %v", err)
	}
	patch("")
	rr = doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+doc.ID+"/items/ep/run", map[string]any{"redraw": true})
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	done = waitForBatchStatus(t, srv, doc.ID, "completed")
	im, err := srv.DB.GetImage(done.Items[0].PlanSlides[0].ImageID)
	if err != nil {
		t.Fatal(err)
	}
	verify(im.Prompt)
}
