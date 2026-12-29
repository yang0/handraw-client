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
	if n || !b || !strings.Contains(dlg, "本页必须画出的文字") || !strings.Contains(dlg, "白色漫画气泡") || !strings.Contains(dlg, "看清楚") || strings.Contains(dlg, "他的手在发抖。") {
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
		theme := "主题：" + orderedComicLetteringGuide + "\n旁白：「我等了三个小时。」\n音效字：「啪！」\n对白气泡（指向林遥）：「看清楚，十六点五十二分。」\n对白气泡（指向办事员）：「你确定？」\n旁白：「他的手在发抖。」\n\n按顺序显示主题中的文字。"
		suffix := srv.Rules().GraphicTextSuffix
		if !strings.HasSuffix(body, theme+"\n\n"+suffix) || strings.Count(body, "按顺序显示主题中的文字。") != 1 || strings.Count(body, suffix) != 1 {
			t.Fatalf("wrong comic text order or suffix: %s", body)
		}
		if !strings.Contains(body, srv.Rules().ComicNarrationInstruction) || !strings.Contains(body, srv.Rules().ComicBubbleInstruction) {
			t.Fatalf("ordered comic prompt missing comic storyboard directives: %s", body)
		}
		last := -1
		for _, part := range []string{"图型：", "排版要求：", "风格名称：", srv.Rules().ComicBubbleInstruction, "主题：" + orderedComicLetteringGuide} {
			if pos := strings.Index(body, part); pos <= last {
				t.Fatalf("wrong position of %q in %s", part, body)
			} else {
				last = pos
			}
		}
		for _, word := range []string{eventMarker, "勿印成字", "拍下回执", "画面可服务", "滋啦", "旧稿声", "压低声音", "手拍桌子", "[旁白]", "[SFX]", "封面主卡", "悬念封面"} {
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

func TestNovelScriptSceneTextFallbackWhenImageMissing(t *testing.T) {
	b := &XHSBatchDoc{
		WorkflowKind: WorkflowKindNovelPromo,
		VisualConfig: BatchVisualConfig{IPRefMode: IPRefModeAll},
		NovelBible: NormalizeNovelBible(&NovelBible{
			Characters: []NovelCharacter{
				{ID: "lin", Name: "林遥", Appearance: "浅色风衣", RefSpecs: []generateItemRef{{Path: "lin.png"}}},
			},
			Scenes: []NovelScene{
				{ID: "hall", Name: "办事大厅", Description: "灰白大理石地面，长条木质柜台与冷白顶灯"},
			},
		}),
	}
	it := BatchTopicItem{
		SourceExcerpt: letteringFixture,
		PlanSlides: []BatchSlidePlan{
			{Theme: "拍下回执", CharacterIDs: []string{"lin"}, SceneID: "hall"},
		},
	}

	// 1. Missing scene image: keep scene text prompt in orderedComicText mode without leaking character appearance.
	noImg := buildSlideGenerateItem(b, it, 0, "")
	if !noImg.orderedComicText {
		t.Fatalf("expected orderedComicText=true, got %+v", noImg)
	}
	if len(noImg.Refs) != 1 || noImg.Refs[0] != "lin.png" {
		t.Fatalf("expected only character ref when scene has no image, got %+v", noImg.Refs)
	}
	if !strings.Contains(noImg.Extra, novelSceneFallbackMarker) ||
		!strings.Contains(noImg.Extra, "办事大厅") ||
		!strings.Contains(noImg.Extra, "灰白大理石地面") {
		t.Fatalf("expected scene text fallback in Extra, got %q", noImg.Extra)
	}
	if strings.Contains(noImg.Extra, "浅色风衣") {
		t.Fatalf("character appearance leaked into ordered Extra: %q", noImg.Extra)
	}

	// 2. Retry helper inserts fallback before 主题： without duplication and strips cleanly when image is added later.
	raw := "图型：四格。画幅：3:4\n\n" + prompt.ComicTextBlock("我等了三个小时。")
	withFallback := insertBeforeComicTheme(raw, noImg.Extra)
	if strings.Count(withFallback, novelSceneFallbackMarker) != 1 ||
		strings.Index(withFallback, novelSceneFallbackMarker) >= strings.Index(withFallback, "主题：") {
		t.Fatalf("unexpected fallback placement: %s", withFallback)
	}
	if again := insertBeforeComicTheme(withFallback, noImg.Extra); again != withFallback {
		t.Fatalf("fallback duplicated on second insert: %s", again)
	}
	if stripped := stripNovelSceneFallback(withFallback); strings.Contains(stripped, novelSceneFallbackMarker) || !strings.Contains(stripped, "主题：我等了三个小时。") {
		t.Fatalf("unexpected strip result: %s", stripped)
	}

	// 3. Present scene image: attach scene ref and skip redundant text fallback in orderedComicText mode.
	b.NovelBible.Scenes[0].RefSpecs = []generateItemRef{{Path: "hall.png"}}
	withImg := buildSlideGenerateItem(b, it, 0, "")
	if len(withImg.Refs) != 2 || withImg.Refs[1] != "hall.png" {
		t.Fatalf("expected scene ref attached, got %+v", withImg.Refs)
	}
	if withImg.Extra != "" {
		t.Fatalf("expected empty Extra when scene image is present, got %q", withImg.Extra)
	}
}

func TestStabilizeIntraSceneLooksPreservesRealTransitions(t *testing.T) {
	bible := NormalizeNovelBible(&NovelBible{
		Characters: []NovelCharacter{
			{
				ID:           "ren",
				Name:         "任雁行",
				ActiveLookID: "look_robe",
				Looks: []NovelCharacterLook{
					{ID: "look_robe", Label: "明光铠外罩素袍"},
					{ID: "look_armor", Label: "明光铠"},
					{ID: "look_boy", Label: "明光铠少年"},
				},
			},
		},
	})

	// Case 1: Isolated A -> B -> A -> C -> A flickers inside the same scene MUST be smoothed.
	flicker := []BatchSlidePlan{
		{Index: 0, SceneID: "sc1", CharacterIDs: []string{"ren"}, Theme: "城楼上并肩说话"},
		{Index: 1, SceneID: "sc1", CharacterIDs: []string{"ren"}, CharacterLooks: map[string]string{"ren": "look_armor"}, Theme: "护宫时伤了好几处，他笑嘻嘻挂上花球"},
		{Index: 2, SceneID: "sc1", CharacterIDs: []string{"ren"}, Theme: "我瞥了眼淡笑"},
		{Index: 3, SceneID: "sc1", CharacterIDs: []string{"ren"}, CharacterLooks: map[string]string{"ren": "look_boy"}, Theme: "三月头上没肯好好开花"},
		{Index: 4, SceneID: "sc1", CharacterIDs: []string{"ren"}, Theme: "等情势平稳我让人重建清河宫"},
	}
	stabilizeIntraSceneLooks(flicker, bible)
	for i, sl := range flicker {
		if got := resolveCharacterLookForSlide(bible.Characters[0], sl, nil).ID; got != "look_robe" {
			t.Fatalf("slide %d flicker was not smoothed: got %q", i, got)
		}
	}

	// Case 2: Genuine sticky mid-scene transition (A -> A -> B -> B) MUST be preserved!
	sticky := []BatchSlidePlan{
		{Index: 0, SceneID: "sc1", CharacterIDs: []string{"ren"}, Theme: "城楼初见"},
		{Index: 1, SceneID: "sc1", CharacterIDs: []string{"ren"}, Theme: "警钟骤响"},
		{Index: 2, SceneID: "sc1", CharacterIDs: []string{"ren"}, CharacterLooks: map[string]string{"ren": "look_armor"}, Theme: "他一把脱下外罩素袍露出明光铠"},
		{Index: 3, SceneID: "sc1", CharacterIDs: []string{"ren"}, CharacterLooks: map[string]string{"ren": "look_armor"}, Theme: "拔刀迎敌"},
	}
	stabilizeIntraSceneLooks(sticky, bible)
	if resolveCharacterLookForSlide(bible.Characters[0], sticky[2], nil).ID != "look_armor" ||
		resolveCharacterLookForSlide(bible.Characters[0], sticky[3], nil).ID != "look_armor" {
		t.Fatalf("genuine mid-scene transition was wrongly overwritten: %+v", sticky)
	}

	// Case 3: Explicit [用户指定] override MUST NEVER be smoothed even if isolated.
	bibleWithUser := NormalizeNovelBible(&NovelBible{
		Characters:    bible.Characters,
		ShotLookNotes: []string{"第10行：任雁行(ren) → 明光铠(look_armor) [用户指定]"},
	})
	userPinned := []BatchSlidePlan{
		{Index: 0, SceneID: "sc1", CharacterIDs: []string{"ren"}, Theme: "一"},
		{Index: 1, SceneID: "sc1", CharacterIDs: []string{"ren"}, CharacterLooks: map[string]string{"ren": "look_armor"}, Theme: "二"},
		{Index: 2, SceneID: "sc1", CharacterIDs: []string{"ren"}, Theme: "三"},
	}
	stabilizeIntraSceneLooks(userPinned, bibleWithUser)
	if resolveCharacterLookForSlide(bibleWithUser.Characters[0], userPinned[1], nil).ID != "look_armor" {
		t.Fatalf("user-specified look was wrongly smoothed")
	}
}

func TestBuildPromptReturnsNovelSceneFallbackWithoutPollutingEditable(t *testing.T) {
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

	slide := BatchSlidePlan{
		Index:        0,
		Theme:        "拍下回执",
		CharacterIDs: []string{"lin"},
		SceneID:      "hall",
	}
	makeBible := func(withSceneImg bool) *NovelBible {
		sc := NovelScene{
			ID:          "hall",
			Name:        "办事大厅",
			Description: "灰白大理石地面，长条木质柜台与冷白顶灯",
		}
		if withSceneImg {
			sc.RefSpecs = []generateItemRef{{Path: "hall.png"}}
		}
		return NormalizeNovelBible(&NovelBible{
			Characters: []NovelCharacter{
				{ID: "lin", Name: "林遥", Appearance: "浅色风衣", RefSpecs: []generateItemRef{{Path: "lin.png"}}},
			},
			Scenes: []NovelScene{sc},
		})
	}

	h := srv.Handler()
	// 1. Missing scene image: sceneFallbackPrompt + result.* contain fallback, editablePrompt stays clean.
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"mode":           "graphic-text",
		"style":          "FA-002",
		"theme":          slide.Theme,
		"layout":         "SB-002",
		"comicNarration": true,
		"comicBubble":    true,
		"novelPage":      novelPageCopy{Source: letteringFixture, Count: 2, Slide: slide},
		"novelBible":     makeBible(false),
		"ipRefMode":      IPRefModeAll,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Result              prompt.Result `json:"result"`
		EditablePrompt      string        `json:"editablePrompt"`
		SceneFallbackPrompt string        `json:"sceneFallbackPrompt"`
		AnchorBlockPrompt   string        `json:"anchorBlockPrompt"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.SceneFallbackPrompt, novelSceneFallbackMarker) ||
		!strings.Contains(resp.SceneFallbackPrompt, "办事大厅") ||
		!strings.Contains(resp.SceneFallbackPrompt, "灰白大理石地面") {
		t.Fatalf("expected sceneFallbackPrompt with marker, name, and description, got %q", resp.SceneFallbackPrompt)
	}
	if !strings.Contains(resp.Result.Zh, novelSceneFallbackMarker) ||
		!strings.Contains(resp.Result.Primary, novelSceneFallbackMarker) {
		t.Fatalf("expected fallback marker in result.zh/primary, got zh=%q primary=%q", resp.Result.Zh, resp.Result.Primary)
	}
	if strings.Contains(resp.EditablePrompt, novelSceneFallbackMarker) {
		t.Fatalf("editablePrompt must not contain scene fallback marker (to prevent duplication on override save): %q", resp.EditablePrompt)
	}
	if !strings.Contains(resp.AnchorBlockPrompt, "办事大厅") {
		t.Fatalf("expected anchorBlockPrompt to retain scene description for override mode, got %q", resp.AnchorBlockPrompt)
	}

	// 2. Scene image present: sceneFallbackPrompt is empty and result.* omits fallback marker.
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"mode":           "graphic-text",
		"style":          "FA-002",
		"theme":          slide.Theme,
		"layout":         "SB-002",
		"comicNarration": true,
		"comicBubble":    true,
		"novelPage":      novelPageCopy{Source: letteringFixture, Count: 2, Slide: slide},
		"novelBible":     makeBible(true),
		"ipRefMode":      IPRefModeAll,
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr2.Code, rr2.Body.String())
	}
	var resp2 struct {
		Result              prompt.Result `json:"result"`
		SceneFallbackPrompt string        `json:"sceneFallbackPrompt"`
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.SceneFallbackPrompt != "" {
		t.Fatalf("expected empty sceneFallbackPrompt when scene image exists, got %q", resp2.SceneFallbackPrompt)
	}
	if strings.Contains(resp2.Result.Zh, novelSceneFallbackMarker) || strings.Contains(resp2.Result.Primary, novelSceneFallbackMarker) {
		t.Fatalf("unexpected fallback marker when scene image exists: zh=%q primary=%q", resp2.Result.Zh, resp2.Result.Primary)
	}
}

func TestNovelPromptInlineTakeOverFlags(t *testing.T) {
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

	bible := NormalizeNovelBible(&NovelBible{
		Characters: []NovelCharacter{
			{ID: "lin", Name: "林遥", Appearance: "浅色风衣", RefSpecs: []generateItemRef{{Path: "lin.png"}}},
		},
		Scenes: []NovelScene{
			{ID: "hall", Name: "办事大厅", Description: "灰白大理石地面，长条木质柜台与冷白顶灯"},
		},
	})
	doc := &XHSBatchDoc{
		WorkflowKind: WorkflowKindNovelPromo,
		VisualConfig: BatchVisualConfig{IPRefMode: IPRefModeAll},
		NovelBible:   bible,
	}

	// 1. skipAutoSceneAnchor with character + scene: keeps character anchor, omits scene line.
	it := BatchTopicItem{
		SourceExcerpt: letteringFixture,
		PlanSlides: []BatchSlidePlan{{
			Index:               0,
			Theme:               "拍下回执",
			CharacterIDs:        []string{"lin"},
			SceneID:             "hall",
			PromptOverride:      "自定义构图：大厅雨夜",
			SkipAutoSceneAnchor: true,
		}},
	}
	gi := buildSlideGenerateItem(doc, it, 0, "")
	if !strings.Contains(gi.Extra, "林遥") || !strings.Contains(gi.Extra, "浅色风衣") {
		t.Fatalf("expected character anchor preserved, got %q", gi.Extra)
	}
	if strings.Contains(gi.Extra, "办事大厅") || strings.Contains(gi.Extra, novelSceneFallbackMarker) {
		t.Fatalf("expected scene line stripped from Extra, got %q", gi.Extra)
	}

	// 2. skipAutoSceneAnchor with scene only: Extra becomes empty.
	itSceneOnly := BatchTopicItem{
		SourceExcerpt: letteringFixture,
		PlanSlides: []BatchSlidePlan{{
			Index:               0,
			Theme:               "空镜",
			SceneID:             "hall",
			PromptOverride:      "自定义空镜",
			SkipAutoSceneAnchor: true,
		}},
	}
	if giOnly := buildSlideGenerateItem(doc, itSceneOnly, 0, ""); giOnly.Extra != "" {
		t.Fatalf("expected empty Extra for scene-only takeover, got %q", giOnly.Extra)
	}

	// 3. skipAutoAnchor: drops entire anchor block.
	itFull := BatchTopicItem{
		SourceExcerpt: letteringFixture,
		PlanSlides: []BatchSlidePlan{{
			Index:          0,
			Theme:          "拍下回执",
			CharacterIDs:   []string{"lin"},
			SceneID:        "hall",
			PromptOverride: "完整接管正文",
			SkipAutoAnchor: true,
		}},
	}
	if giFull := buildSlideGenerateItem(doc, itFull, 0, ""); giFull.Extra != "" {
		t.Fatalf("expected empty Extra for full anchor takeover, got %q", giFull.Extra)
	}

	// 4. Inline marker safeguard even without flags.
	itMarker := BatchTopicItem{
		SourceExcerpt: letteringFixture,
		PlanSlides: []BatchSlidePlan{{
			Index:          0,
			Theme:          "拍下回执",
			CharacterIDs:   []string{"lin"},
			SceneID:        "hall",
			PromptOverride: novelSceneFallbackMarker + "自改大厅\n\n拍下回执",
		}},
	}
	giMarker := buildSlideGenerateItem(doc, itMarker, 0, "")
	if !strings.Contains(giMarker.Extra, "林遥") || strings.Contains(giMarker.Extra, "办事大厅") {
		t.Fatalf("expected inline scene marker to prevent duplicate scene line, got %q", giMarker.Extra)
	}
	itAnchorMarker := BatchTopicItem{
		SourceExcerpt: letteringFixture,
		PlanSlides: []BatchSlidePlan{{
			Index:          0,
			Theme:          "拍下回执",
			CharacterIDs:   []string{"lin"},
			SceneID:        "hall",
			PromptOverride: "正文\n\n" + novelAnchorMarker + "\n- 林遥",
		}},
	}
	if giAM := buildSlideGenerateItem(doc, itAnchorMarker, 0, ""); giAM.Extra != "" {
		t.Fatalf("expected inline anchor marker to prevent duplicate anchor block, got %q", giAM.Extra)
	}

	// 5. POST /api/prompt respects skipAutoSceneAnchor & skipAutoAnchor.
	h := srv.Handler()
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"mode":           "graphic-text",
		"style":          "FA-002",
		"theme":          "拍下回执",
		"layout":         "SB-002",
		"comicNarration": true,
		"comicBubble":    true,
		"novelPage":      novelPageCopy{Source: letteringFixture, Count: 2, Slide: it.PlanSlides[0]},
		"novelBible":     bible,
		"ipRefMode":      IPRefModeAll,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		SceneFallbackPrompt string `json:"sceneFallbackPrompt"`
		AnchorBlockPrompt   string `json:"anchorBlockPrompt"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.SceneFallbackPrompt != "" || !strings.Contains(resp.AnchorBlockPrompt, "林遥") || strings.Contains(resp.AnchorBlockPrompt, "办事大厅") {
		t.Fatalf("unexpected /api/prompt reply with skipAutoSceneAnchor: %+v", resp)
	}

	rrFull := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"mode":           "graphic-text",
		"style":          "FA-002",
		"theme":          "拍下回执",
		"layout":         "SB-002",
		"comicNarration": true,
		"comicBubble":    true,
		"novelPage":      novelPageCopy{Source: letteringFixture, Count: 2, Slide: itFull.PlanSlides[0]},
		"novelBible":     bible,
		"ipRefMode":      IPRefModeAll,
	})
	if rrFull.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rrFull.Code, rrFull.Body.String())
	}
	var respFull struct {
		SceneFallbackPrompt string `json:"sceneFallbackPrompt"`
		AnchorBlockPrompt   string `json:"anchorBlockPrompt"`
	}
	if err := json.Unmarshal(rrFull.Body.Bytes(), &respFull); err != nil {
		t.Fatal(err)
	}
	if respFull.SceneFallbackPrompt != "" || respFull.AnchorBlockPrompt != "" {
		t.Fatalf("expected empty auto-append prompts with skipAutoAnchor, got %+v", respFull)
	}
}

func TestNovelStoryboardEnsuresAtLeastOneCharacter(t *testing.T) {
	bible := NormalizeNovelBible(&NovelBible{
		Characters: []NovelCharacter{
			{ID: "lead", Name: "林遥", Appearance: "浅色风衣"},
			{ID: "clerk", Name: "办事员", Appearance: "深蓝制服"},
			{ID: "guard", Name: "守卫", Appearance: "灰甲"},
		},
		Scenes: []NovelScene{
			{ID: "hall", Name: "办事大厅", Description: "冷白顶灯与木质柜台"},
		},
	})
	lookup := map[string]string{"lin": "lead", "林遥": "lead", "clerk": "clerk", "办事员": "clerk", "guard": "guard", "守卫": "guard"}

	// 1. Priority 1: dialogue speaker wins over neighbor and first character.
	sDlg := BatchSlidePlan{OnScreenDialogues: []SlideOnScreenDialogue{{CharacterName: "办事员", Line: "你确定？"}}}
	ensureNovelSlideHasCharacter(&sDlg, bible, []BatchSlidePlan{{CharacterIDs: []string{"guard"}}, sDlg}, 1, lookup, "空镜描述")
	if len(sDlg.CharacterIDs) != 1 || sDlg.CharacterIDs[0] != "clerk" {
		t.Fatalf("expected speaker clerk, got %v", sDlg.CharacterIDs)
	}

	// 2. Priority 2: explicit name in slide text wins over neighbor.
	sTxt := BatchSlidePlan{}
	ensureNovelSlideHasCharacter(&sTxt, bible, []BatchSlidePlan{{CharacterIDs: []string{"lead"}}, sTxt}, 1, lookup, "守卫转身关上铁门")
	if len(sTxt.CharacterIDs) != 1 || sTxt.CharacterIDs[0] != "guard" {
		t.Fatalf("expected mentioned guard, got %v", sTxt.CharacterIDs)
	}

	// 3. Priority 3: nearest neighbor slide (preferring previous slide on tie).
	sNei := BatchSlidePlan{}
	ensureNovelSlideHasCharacter(&sNei, bible, []BatchSlidePlan{
		{CharacterIDs: []string{"clerk"}},
		sNei,
		{CharacterIDs: []string{"guard"}},
	}, 1, lookup, "雨夜街道")
	if len(sNei.CharacterIDs) != 1 || sNei.CharacterIDs[0] != "clerk" {
		t.Fatalf("expected nearest previous clerk, got %v", sNei.CharacterIDs)
	}

	// 4. Priority 4: fallback to first bible character when no clue or populated neighbor exists.
	sFirst := BatchSlidePlan{}
	ensureNovelSlideHasCharacter(&sFirst, bible, []BatchSlidePlan{sFirst}, 0, lookup, "远景城楼")
	if len(sFirst.CharacterIDs) != 1 || sFirst.CharacterIDs[0] != "lead" {
		t.Fatalf("expected fallback lead, got %v", sFirst.CharacterIDs)
	}

	// 5. Already populated slide stays untouched.
	sKeep := BatchSlidePlan{CharacterIDs: []string{"guard"}}
	ensureNovelSlideHasCharacter(&sKeep, bible, []BatchSlidePlan{{CharacterIDs: []string{"lead"}}}, 1, lookup, "林遥走进大厅")
	if len(sKeep.CharacterIDs) != 1 || sKeep.CharacterIDs[0] != "guard" {
		t.Fatalf("expected existing guard preserved, got %v", sKeep.CharacterIDs)
	}

	// 6. Empty bible is a safe no-op.
	sEmpty := BatchSlidePlan{}
	ensureNovelSlideHasCharacter(&sEmpty, &NovelBible{}, nil, 0, lookup, "远景城楼")
	if len(sEmpty.CharacterIDs) != 0 {
		t.Fatalf("expected empty CharacterIDs with empty bible, got %v", sEmpty.CharacterIDs)
	}

	// 7. Integration: planNovelPromoSlides & planSingleNovelPromoSlide enforce >=1 char even when LLM returns [].
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	layouts := `[{"id":"SB-006","category":"comic-storyboard","name":"单幅","prompt_zh":"单幅漫画。"}]`
	if err := os.WriteFile(filepath.Join(srv.PackDir, "references", "layouts.json"), []byte(layouts), 0644); err != nil {
		t.Fatal(err)
	}
	pack, err := resources.Load(srv.PackDir)
	if err != nil {
		t.Fatal(err)
	}
	resources.SetCurrent(pack)
	setupMockOpenAIForBatch(t)
	r := srv.xhsBatch()
	doc := XHSBatchDoc{
		ID:             "batch_no_empty_cast",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyComicStoryboard,
		VisualConfig:   BatchVisualConfig{Style1: "FA-002", Layout: "SB-006", ModelRef: "mockxhs:img-1"},
		CopyConfig:     BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mockxhs:txt-1"},
		NovelBible:     bible,
		Items: []BatchTopicItem{{
			ID:            "ep",
			Topic:         "大厅风波",
			SourceExcerpt: letteringFixture,
			Enabled:       true,
			ImageCount:    2,
			PlanSlides:    []BatchSlidePlan{{Index: 0, Theme: "大厅"}, {Index: 1, Theme: "柜台", CharacterIDs: []string{"guard"}}},
		}},
	}
	planned, _, _, err := r.planNovelPromoSlides(context.Background(), &doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, sl := range planned {
		if len(sl.CharacterIDs) == 0 {
			t.Fatalf("planned slide P%d must have >=1 character, got %+v", i+1, sl)
		}
	}
	doc.Items[0].PlanSlides = planned
	replanned, err := r.planSingleNovelPromoSlide(context.Background(), &doc, 0, 0, PlanSingleSlideOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(replanned.CharacterIDs) == 0 {
		t.Fatalf("replanned slide P1 must have >=1 character, got %+v", replanned)
	}

	// 8. Planning canonicalization must not truncate slides with >3 on-stage characters.
	fourIDs := canonicalizeAssetIDs([]string{"lead", "clerk", "guard", "extra"}, map[string]string{
		"lead": "lead", "clerk": "clerk", "guard": "guard", "extra": "extra",
	}, 0)
	if len(fourIDs) != 4 {
		t.Fatalf("expected all 4 characters preserved without max-3 cap, got %v", fourIDs)
	}
}

func TestScriptParserMarkdownSpeakersTriangleCuesAndHighPageCount_980(t *testing.T) {
	// 1. Markdown bold & bulleted speaker lines in script_md MUST parse as dialogue cues (NOT silent pure-image).
	mdBold := `## 场1 内 · 停尸间 · 午夜
人物：陈默（我；黑风衣）、老陆

停尸间白灯滋滋作响。

**陈默**：爸？你不是已经走了吗？

- **老陆**（压低声音）：别信警察，十二点前过来！

* 陈默：是谁在冒充我爸？

[画面文字] 来电显示：爸爸`
	scMD := parseNovelScript(mdBold, 1)
	if scMD.Format() != ScriptFormatMD || !scMD.IsStructured() {
		t.Fatalf("expected structured script_md, got format=%q pages=%d", scMD.Format(), len(scMD.pages))
	}
	if len(scMD.pages[0]) != 4 {
		t.Fatalf("expected 3 dialogue cues + 1 画面文字 cue, got %+v", scMD.pages[0])
	}
	txt, hasN, hasB := scMD.lettering(BatchSlidePlan{Index: 0}, true, true)
	if !hasN || !hasB || strings.Contains(txt, "无字剧情画面") {
		t.Fatalf("markdown speakers fell through to silent page: hasN=%v hasB=%v txt=%s", hasN, hasB, txt)
	}
	if !strings.Contains(txt, orderedComicLetteringGuide) ||
		!strings.Contains(txt, "对白气泡（指向陈默）：「爸？你不是已经走了吗？」") ||
		!strings.Contains(txt, "对白气泡（指向老陆）：「别信警察，十二点前过来！」") ||
		!strings.Contains(txt, "画面文字：「来电显示：爸爸」") {
		t.Fatalf("missing parsed dialogue or 画面文字 in lettering: %s", txt)
	}
	if vis := scMD.mainVisual(0); strings.Contains(vis, "勿印成字") || strings.Contains(vis, "禁止把这段画面说明印成文字") || strings.Contains(vis, "配字要求") {
		t.Fatalf("mainVisual must not contain legacy negative suppression phrasing: %s", vis)
	} else if !strings.Contains(vis, "画面场景与动作参考") || !strings.Contains(vis, "停尸间白灯滋滋作响") {
		t.Fatalf("mainVisual missing positive visual staging: %s", vis)
	}

	// 2. scanScriptTriangle MUST match 【旁白】/[旁白]/[VO]/[OS]/【对白】/【字幕】 as addCue (NOT addVisual).
	triSrc := `1-1 午夜 内 停尸间
人物：陈默（我；黑风衣）、父亲
△ 惨白灯光照在白布上。
【旁白】午夜零点，手机疯狂震动。
[VO] 陈默：不可能，他已经死了。
[OS] 父亲：别信警察，我不是自杀！
【对白】陈默：爸，你在哪？
【字幕】第1集 · 死人来电`
	scTri := parseNovelScript(triSrc, 1)
	if scTri.Format() != ScriptFormatTriangle || !scTri.IsStructured() {
		t.Fatalf("expected structured script_triangle, got format=%q", scTri.Format())
	}
	if len(scTri.pages[0]) != 5 {
		t.Fatalf("expected 5 cues in triangle script, got %d: %+v", len(scTri.pages[0]), scTri.pages[0])
	}
	triTxt, triN, triB := scTri.lettering(BatchSlidePlan{Index: 0}, true, true)
	if !triN || !triB {
		t.Fatalf("expected both narration and bubble true for triangle cues, got n=%v b=%v", triN, triB)
	}
	for _, want := range []string{
		"旁白：「午夜零点，手机疯狂震动。」",
		"内心独白（陈默）：「不可能，他已经死了。」",
		"画外音（父亲）：「别信警察，我不是自杀！」",
		"对白气泡（指向陈默）：「爸，你在哪？」",
		"字幕：「第1集 · 死人来电」",
	} {
		if !strings.Contains(triTxt, want) {
			t.Fatalf("triangle lettering missing %q, got:\n%s", want, triTxt)
		}
	}

	// 3. parseNovelScript MUST support longer episodes (> 20 pages, up to 60) instead of silently returning empty.
	var longBuf strings.Builder
	for i := 1; i <= 25; i++ {
		longBuf.WriteString("[画面] 场景推进镜头。\n")
		longBuf.WriteString("陈默：台词第" + string(rune('A'+(i-1)%26)) + "句。\n")
	}
	scLong := parseNovelScript(longBuf.String(), 25)
	if !scLong.IsStructured() || len(scLong.pages) != 25 {
		t.Fatalf("expected 25 parsed pages (>20 cap raised), got structured=%v len=%d", scLong.IsStructured(), len(scLong.pages))
	}
	if scTooLong := parseNovelScript(longBuf.String(), 61); scTooLong.IsStructured() {
		t.Fatalf("expected count=61 to remain capped, got %d pages", len(scTooLong.pages))
	}
}

func TestComicNarrationDefaultsUnifiedAcrossNovelEntrypoints_980(t *testing.T) {
	// 1. resolveSlideComicFlags defaults BOTH narration and bubble to true for novel_promo,
	//    while respecting explicit false overrides on batch or slide.
	b := &XHSBatchDoc{WorkflowKind: WorkflowKindNovelPromo}
	n, bub := resolveSlideComicFlags(b, BatchSlidePlan{})
	if !n || !bub {
		t.Fatalf("novel_promo resolveSlideComicFlags default must be (true,true), got (%v,%v)", n, bub)
	}
	nOff, bubOn := resolveSlideComicFlags(b, BatchSlidePlan{ComicNarration: boolPtr(false)})
	if nOff || !bubOn {
		t.Fatalf("explicit slide ComicNarration=false must be respected, got (%v,%v)", nOff, bubOn)
	}

	// 2. normalizeBatchDoc defaults non-canvas novel_promo to ComicNarration=true, ComicBubble=true, ComicGraphicText=true,
	//    while preserving explicit false flags.
	docDefault := &XHSBatchDoc{WorkflowKind: WorkflowKindNovelPromo}
	normalizeBatchDoc(docDefault)
	if docDefault.VisualConfig.ComicNarration == nil || !*docDefault.VisualConfig.ComicNarration ||
		docDefault.VisualConfig.ComicBubble == nil || !*docDefault.VisualConfig.ComicBubble ||
		!docDefault.VisualConfig.ComicGraphicText || docDefault.VisualConfig.Mode != "graphic-text" {
		t.Fatalf("normalizeBatchDoc non-canvas novel_promo defaults mismatch: %+v", docDefault.VisualConfig)
	}
	docExplicitOff := &XHSBatchDoc{
		WorkflowKind: WorkflowKindNovelPromo,
		VisualConfig: BatchVisualConfig{
			ComicNarration:   boolPtr(false),
			ComicBubble:      boolPtr(false),
			ComicGraphicText: false,
			Mode:             "pure-image",
		},
	}
	normalizeBatchDoc(docExplicitOff)
	if *docExplicitOff.VisualConfig.ComicNarration || *docExplicitOff.VisualConfig.ComicBubble || docExplicitOff.VisualConfig.ComicGraphicText {
		t.Fatalf("normalizeBatchDoc must respect explicit false for non-canvas novel_promo: %+v", docExplicitOff.VisualConfig)
	}
}
