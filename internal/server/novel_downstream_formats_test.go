package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	downstreamPromoFixture = `# 渡口
林遥（我；浅色风衣）
[画面] 雨夜码头，林遥冲上栈道。
[旁白] 我赶到的时候，船已经开了。
[SFX] 哗啦
[画面] 岸边孤灯下，周叔提着旧灯笼回头。
周叔：明天再来吧。
我：好。`

	downstreamScriptMDFixture = `# 雨夜码头
## 场1 外 · 青石码头 · 夜
人物：林遥（我；浅色风衣）、周叔（深蓝棉袄）、船老大（蓑衣）
场景：青石码头浸在细雨里，栈桥尽头一盏孤灯晃动。
林遥撑伞冲上栈道，鞋底踩起一片水花。
[VO] 林遥：我赶到的时候，船已经开了。
[VO] 雨越下越大。
[SFX] 哗啦（浪拍栈桥）
## 场2 外 · 岸边石阶 · 夜
周叔提着旧灯笼站在石阶上，伸手示意她回头。
周叔（压低声音）：明天再来吧。
[OS] 船老大：解缆开船！
## 场3 外 · 渡口远景 · 夜
孤舟缓缓没入浓雾，只剩一豆昏黄灯火。`

	downstreamTriangleFixture = `1-1 青石码头 夜 外
人物：林遥（我；浅色风衣）、周叔（深蓝棉袄）
△ 暴雨拍打木栈道，林遥收伞急步跑向渡口。
▲ 远去的乌篷船只剩船尾一盏风灯。
林遥OS：我赶到的时候，船已经开了。
【音效】轰隆（闷雷）
1-2 岸边石阶 夜 外
△ 周叔提着旧灯笼挡在石阶前。
周叔（摇头）：明天再来吧。
陌生路人OS：今晚风浪太大了。
1-3 码头空镜 夜 外
△ 栈桥空无一人，雨丝在灯晕里斜斜落下。`

	downstreamProseFixture = `暮色沉沉，暴雨把青石码头浇得发亮。林遥一路奔到木栈道尽头时，最后一班乌篷船已经缓缓离岸，只剩船尾一盏昏黄风灯在雨雾里摇晃。她攥紧湿透的伞柄，站在原地喘气，看着江面一圈圈散开的涟漪。身后石阶传来脚步声，周叔提着旧灯笼走近，低声劝她今晚风浪太急，还是先回去等明早头班船。`
)

func setupCapturingTextModelServer(t *testing.T, replyFn func(sys, user string) string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		var sys, usr string
		for _, m := range body.Messages {
			switch m.Role {
			case "system":
				sys = m.Content
			case "user":
				usr = m.Content
			}
		}
		text := replyFn(sys, usr)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": text}},
			},
		})
	}))
	t.Cleanup(srv.Close)

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockfmt",
			Name:    "MockFormat",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: srv.URL + "/v1",
			Enabled: true,
			Models: []settings.Model{
				{ID: "txt-1", Label: "MockText", Kind: "text"},
			},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mockfmt", "sk-test-key")
}

func setupDownstreamLayoutsPack(t *testing.T, srv *Server) {
	t.Helper()
	layouts := `[
		{"id":"SB-002","category":"comic-storyboard","name":"四格","prompt_zh":"四格漫画。"},
		{"id":"SB-003","category":"comic-storyboard","name":"大小格","prompt_zh":"大小格漫画。"},
		{"id":"SB-006","category":"comic-storyboard","name":"中央大格","prompt_zh":"中央大格漫画。"},
		{"id":"SB-007","category":"comic-storyboard","name":"对角切割","prompt_zh":"对角切割漫画。"},
		{"id":"SC-025","category":"social-card","name":"漫画社媒卡","prompt_zh":"漫画社媒卡。"}
	]`
	if err := os.WriteFile(filepath.Join(srv.PackDir, "references", "layouts.json"), []byte(layouts), 0o644); err != nil {
		t.Fatal(err)
	}
	pack, err := resources.Load(srv.PackDir)
	if err != nil {
		t.Fatal(err)
	}
	resources.SetCurrent(pack)
}

func makeDownstreamBible() *NovelBible {
	return NormalizeNovelBible(&NovelBible{
		ID:    "kit_dock",
		Title: "雨夜渡口",
		Characters: []NovelCharacter{
			{
				ID:           "lin",
				Name:         "林遥",
				RoleTag:      "女主",
				ActiveLookID: "look_rain",
				Looks: []NovelCharacterLook{
					{ID: "look_day", Label: "晴日素裙", Appearance: "白色棉裙", RefSpecs: []generateItemRef{{Path: "lin_day.png"}}},
					{ID: "look_rain", Label: "雨夜风衣", Appearance: "浅色风衣、湿润黑长发", RefSpecs: []generateItemRef{{Path: "lin_rain.png"}}},
				},
				VoiceID: "voice_lin",
			},
			{
				ID:         "zhou",
				Name:       "周叔",
				Aliases:    []string{"船夫"},
				RoleTag:    "配角",
				Appearance: "深蓝棉袄，提着旧油灯",
				RefSpecs:   []generateItemRef{{Path: "zhou.png"}},
				VoiceID:    "voice_zhou",
			},
			{
				ID:         "captain",
				Name:       "船老大",
				RoleTag:    "配角",
				Appearance: "深褐蓑衣戴斗笠",
				RefSpecs:   []generateItemRef{{Path: "captain.png"}},
				VoiceID:    "voice_captain",
			},
		},
		Scenes: []NovelScene{
			{ID: "dock", Name: "青石码头", Description: "青石板浸在细雨里，木栈桥尽头挂着孤灯"},
		},
	})
}

func TestDownstreamStoryboardPlanningAll4Formats(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	setupDownstreamLayoutsPack(t, srv)

	var mu sync.Mutex
	var capturedSys, capturedUser string
	setupCapturingTextModelServer(t, func(sys, user string) string {
		mu.Lock()
		capturedSys, capturedUser = sys, user
		mu.Unlock()
		if strings.Contains(sys, "只针对指定的单独一镜") {
			if strings.Contains(sys, novelScriptPlanGuide) {
				return `{"slide":{"role":"body","layout":"SB-006","title":"渡口夜雨","characterIds":["lin"],"characterLooks":{"lin":"look_rain"},"sceneId":"dock"}}`
			}
			return `{"slide":{"role":"body","visualKind":"comic_panel","layout":"SB-006","title":"散文单镜重规划","theme":"雨夜码头上林遥握紧湿透的伞柄，目光紧锁远去的船影。","characterIds":["lin"],"sceneId":"dock","onScreenDialogues":[{"characterId":"lin","characterName":"林遥","line":"等等我！"}],"onScreenSfx":["哗啦"]}}`
		}
		if strings.Contains(sys, novelScriptPlanGuide) {
			if strings.Contains(user, "〔P3〕") {
				return `{"style":"FA-002","slides":[
					{"role":"body","layout":"SB-006","title":"赶船","characterIds":["lin"],"characterLooks":{"lin":"look_rain"},"sceneId":"dock"},
					{"role":"body","layout":"SB-003","title":"劝返","characterIds":["zhou","captain"],"sceneId":"dock"},
					{"role":"body","layout":"SB-007","title":"远舟","characterIds":["lin"],"sceneId":"dock"}
				]}`
			}
			return `{"style":"FA-002","slides":[
				{"role":"body","layout":"SB-006","title":"赶船","characterIds":["lin"],"sceneId":"dock"},
				{"role":"body","layout":"SB-003","title":"劝返","characterIds":["zhou","lin"],"sceneId":"dock"}
			]}`
		}
		return `{"style":"FA-002","slides":[
			{"role":"cover","visualKind":"comic_panel","layout":"SB-006","title":"雨夜奔赴","theme":"暴雨浇透青石码头，浅色风衣的林遥冲到木栈道尽头，看着乌篷船缓缓离岸。","characterIds":["lin"],"sceneId":"dock","onScreenDialogues":[{"characterId":"lin","characterName":"林遥","line":"船已经开了！"}],"onScreenSfx":["哗啦"]},
			{"role":"summary","visualKind":"comic_panel","layout":"SB-003","title":"孤灯劝返","theme":"周叔提着旧灯笼走上石阶，在雨幕中挡住林遥去路。","characterIds":["zhou","lin"],"sceneId":"dock","onScreenDialogues":[{"characterId":"zhou","characterName":"周叔","line":"明早再来吧。"}]}
		]}`
	})

	r := srv.xhsBatch()
	bible := makeDownstreamBible()

	makeDoc := func(src string, count int) *XHSBatchDoc {
		return &XHSBatchDoc{
			ID:             "batch_plan",
			WorkflowKind:   WorkflowKindNovelPromo,
			FormatStrategy: FormatStrategyComicStoryboard,
			VisualConfig:   BatchVisualConfig{Style1: "FA-002", Layout: "SB-006", ModelRef: "mockfmt:txt-1"},
			CopyConfig:     BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mockfmt:txt-1"},
			NovelBible:     bible,
			Items: []BatchTopicItem{{
				ID:            "ep",
				Topic:         "雨夜渡口",
				SourceExcerpt: src,
				Enabled:       true,
				ImageCount:    count,
			}},
		}
	}

	// 1. promo_script: script-locked, NO visual-staging note added.
	docPromo := makeDoc(downstreamPromoFixture, 2)
	slides, _, _, err := r.planNovelPromoSlidesWithDirection(context.Background(), docPromo, 0, "")
	if err != nil {
		t.Fatalf("promo_script plan failed: %v", err)
	}
	if !strings.Contains(capturedSys, novelScriptPlanGuide) || strings.Contains(capturedSys, novelScriptVisualStagingPlanNote) {
		t.Fatalf("promo_script system prompt mismatch: %s", capturedSys)
	}
	if len(slides) != 2 || slides[0].Role == "cover" || len(slides[1].OnScreenDialogues) != 2 {
		t.Fatalf("promo_script slides mismatch: %+v", slides)
	}

	// 2. script_md: script-locked WITH visual staging clarification + bindSlide for [VO]/[OS]/[SFX].
	docMD := makeDoc(downstreamScriptMDFixture, 3)
	slides, _, _, err = r.planNovelPromoSlidesWithDirection(context.Background(), docMD, 0, "")
	if err != nil {
		t.Fatalf("script_md plan failed: %v", err)
	}
	if !strings.Contains(capturedSys, novelScriptPlanGuide) || !strings.Contains(capturedSys, novelScriptVisualStagingPlanNote) {
		t.Fatalf("script_md must include visual staging note in system prompt: %s", capturedSys)
	}
	if !strings.Contains(capturedUser, "【画面】") || !strings.Contains(capturedUser, "林遥撑伞冲上栈道") {
		t.Fatalf("script_md user prompt missing visual staging cues: %s", capturedUser)
	}
	if len(slides) != 3 || slides[0].Role == "cover" {
		t.Fatalf("script_md slide count/role mismatch: %+v", slides)
	}
	if len(slides[0].OnScreenDialogues) != 1 || slides[0].OnScreenDialogues[0].CharacterID != "lin" || len(slides[0].OnScreenSFX) != 1 {
		t.Fatalf("script_md P1 bindSlide failed for [VO] character + [SFX]: %+v", slides[0])
	}
	if len(slides[1].OnScreenDialogues) != 2 || slides[1].OnScreenDialogues[0].CharacterID != "zhou" || slides[1].OnScreenDialogues[1].CharacterID != "captain" {
		t.Fatalf("script_md P2 bindSlide failed for dialogue + [OS]: %+v", slides[1])
	}
	docMD.Items[0].PlanSlides = slides
	singleMD, err := r.planSingleNovelPromoSlide(context.Background(), docMD, 0, 0, PlanSingleSlideOptions{})
	if err != nil {
		t.Fatalf("script_md single slide plan failed: %v", err)
	}
	if !strings.Contains(capturedSys, novelScriptVisualStagingPlanNote) || !strings.Contains(singleMD.Theme, "【画面】") {
		t.Fatalf("script_md single slide lost staging guidance: sys=%s theme=%s", capturedSys, singleMD.Theme)
	}

	// 3. script_triangle: script-locked WITH visual staging clarification + bindSlide for OS/【音效】.
	docTri := makeDoc(downstreamTriangleFixture, 3)
	slides, _, _, err = r.planNovelPromoSlidesWithDirection(context.Background(), docTri, 0, "")
	if err != nil {
		t.Fatalf("script_triangle plan failed: %v", err)
	}
	if !strings.Contains(capturedSys, novelScriptVisualStagingPlanNote) || !strings.Contains(capturedUser, "【画面】") {
		t.Fatalf("script_triangle missing staging guidance: sys=%s user=%s", capturedSys, capturedUser)
	}
	if len(slides) != 3 || len(slides[0].OnScreenDialogues) != 1 || slides[0].OnScreenDialogues[0].CharacterID != "lin" || len(slides[0].OnScreenSFX) != 1 {
		t.Fatalf("script_triangle P1 bindSlide failed: %+v", slides[0])
	}

	// 4. prose: AI-director mode, raw SourceExcerpt passed, LLM Theme/OnScreenDialogues/SFX preserved.
	docProse := makeDoc(downstreamProseFixture, 2)
	slides, _, _, err = r.planNovelPromoSlidesWithDirection(context.Background(), docProse, 0, "")
	if err != nil {
		t.Fatalf("prose plan failed: %v", err)
	}
	if strings.Contains(capturedSys, novelScriptPlanGuide) {
		t.Fatalf("prose must use AI-director mode, not script-locked mode: %s", capturedSys)
	}
	if !strings.Contains(capturedUser, "暴雨把青石码头浇得发亮") {
		t.Fatalf("prose user prompt missing raw SourceExcerpt: %s", capturedUser)
	}
	if len(slides) != 2 || !strings.Contains(slides[0].Theme, "浅色风衣的林遥") || len(slides[0].OnScreenDialogues) != 1 || len(slides[0].OnScreenSFX) != 1 {
		t.Fatalf("prose LLM-generated slides not preserved: %+v", slides)
	}
	docProse.Items[0].PlanSlides = slides
	singleProse, err := r.planSingleNovelPromoSlide(context.Background(), docProse, 0, 0, PlanSingleSlideOptions{})
	if err != nil {
		t.Fatalf("prose single slide plan failed: %v", err)
	}
	if strings.Contains(capturedSys, novelScriptPlanGuide) || !strings.Contains(singleProse.Theme, "握紧湿透的伞柄") || len(singleProse.OnScreenDialogues) != 1 {
		t.Fatalf("prose single slide plan mismatch: %+v", singleProse)
	}
}

func TestDownstreamPromptAssemblyAndPreviewAll4Formats(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	setupDownstreamLayoutsPack(t, srv)
	bible := makeDownstreamBible()
	h := srv.Handler()

	makeBatch := func(src string, slides []BatchSlidePlan) (*XHSBatchDoc, BatchTopicItem) {
		it := BatchTopicItem{
			ID:            "ep",
			Topic:         "雨夜渡口",
			SourceExcerpt: src,
			ResolvedStyle: "FA-002",
			PlanSlides:    slides,
		}
		b := &XHSBatchDoc{
			ID:             "batch_prompt",
			WorkflowKind:   WorkflowKindNovelPromo,
			FormatStrategy: FormatStrategyComicStoryboard,
			VisualConfig: BatchVisualConfig{
				Style1:           "FA-002",
				Layout:           "SB-006",
				IPRefMode:        IPRefModeAll,
				ComicNarration:   boolPtr(true),
				ComicBubble:      boolPtr(true),
				ComicGraphicText: true,
			},
			NovelBible: bible,
			Items:      []BatchTopicItem{it},
		}
		return b, it
	}

	callPreview := func(src string, count int, sl BatchSlidePlan) (prompt.Result, string, string, string) {
		t.Helper()
		rr := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
			"mode":           "graphic-text",
			"style":          "FA-002",
			"theme":          sl.Theme,
			"layout":         "SB-006",
			"comicNarration": true,
			"comicBubble":    true,
			"novelPage":      novelPageCopy{Source: src, Count: count, Slide: sl},
			"novelBible":     bible,
			"ipRefMode":      IPRefModeAll,
		})
		if rr.Code != http.StatusOK {
			t.Fatalf("POST /api/prompt failed: %d %s", rr.Code, rr.Body.String())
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
		return resp.Result, resp.EditablePrompt, resp.SceneFallbackPrompt, resp.AnchorBlockPrompt
	}

	// 1. promo_script: existing behavior preserved (no eventMarker in ordered Extra).
	slPromo := BatchSlidePlan{Index: 0, Layout: "SB-006", CharacterIDs: []string{"lin"}, SceneID: "dock"}
	bPromo, itPromo := makeBatch(downstreamPromoFixture, []BatchSlidePlan{slPromo, {Index: 1, Layout: "SB-003"}})
	giPromo := buildSlideGenerateItem(bPromo, itPromo, 0, "")
	if !giPromo.orderedComicText || strings.Contains(giPromo.Extra, eventMarker) || !strings.Contains(giPromo.Extra, novelSceneFallbackMarker) {
		t.Fatalf("promo_script generate item mismatch: %+v", giPromo)
	}
	resPromo, editPromo, sfPromo, _ := callPreview(downstreamPromoFixture, 2, slPromo)
	if strings.Contains(editPromo, eventMarker) || !strings.Contains(resPromo.Zh, novelSceneFallbackMarker) || sfPromo == "" {
		t.Fatalf("promo_script preview mismatch: res=%q edit=%q sf=%q", resPromo.Zh, editPromo, sfPromo)
	}

	// 2. script_md: orderedComicText=true, Extra preserves 【本页主画面，勿印成字】 + sceneFallback,
	//    CharacterLooks resolves look_day ref, and preview matches runner placement (before 主题：).
	slMD0 := BatchSlidePlan{Index: 0, Layout: "SB-006", CharacterIDs: []string{"lin"}, CharacterLooks: map[string]string{"lin": "look_day"}, SceneID: "dock"}
	slMD2 := BatchSlidePlan{Index: 2, Layout: "SB-007", CharacterIDs: []string{"lin"}, SceneID: "dock"} // action-only page
	bMD, itMD := makeBatch(downstreamScriptMDFixture, []BatchSlidePlan{slMD0, {Index: 1, Layout: "SB-003"}, slMD2})
	giMD0 := buildSlideGenerateItem(bMD, itMD, 0, "")
	if !giMD0.orderedComicText {
		t.Fatalf("script_md P1 must be orderedComicText: %+v", giMD0)
	}
	if !strings.Contains(giMD0.Extra, eventMarker) || !strings.Contains(giMD0.Extra, "林遥撑伞冲上栈道") || !strings.Contains(giMD0.Extra, novelSceneFallbackMarker) {
		t.Fatalf("script_md P1 Extra must preserve visual staging + scene fallback: %q", giMD0.Extra)
	}
	if !strings.Contains(giMD0.Theme, "我赶到的时候，船已经开了。") || strings.Contains(giMD0.Theme, "林遥撑伞冲上栈道") {
		t.Fatalf("script_md P1 Theme must contain only verbatim lettering, not stage direction: %q", giMD0.Theme)
	}
	if len(giMD0.Refs) != 1 || giMD0.Refs[0] != "lin_day.png" {
		t.Fatalf("script_md P1 CharacterLooks ref mismatch: %+v", giMD0.Refs)
	}
	resMD0, editMD0, _, _ := callPreview(downstreamScriptMDFixture, 3, slMD0)
	if !strings.Contains(resMD0.Zh, eventMarker) || !strings.Contains(resMD0.Zh, "林遥撑伞冲上栈道") || !strings.Contains(editMD0, eventMarker) {
		t.Fatalf("script_md P1 preview missing visual staging: zh=%q edit=%q", resMD0.Zh, editMD0)
	}
	if strings.Index(resMD0.Zh, eventMarker) >= strings.Index(resMD0.Zh, "主题：") {
		t.Fatalf("script_md P1 visual staging must precede 主题： so it is never printed as text: %q", resMD0.Zh)
	}
	// Action-only page (P3) in script_md switches to silent pure-image with visual staging + anchorBlock.
	giMD2 := buildSlideGenerateItem(bMD, itMD, 2, "")
	if giMD2.orderedComicText || giMD2.Mode != "pure-image" || !strings.Contains(giMD2.Theme, eventMarker) || !strings.Contains(giMD2.Theme, "孤舟缓缓没入浓雾") || !strings.Contains(giMD2.Extra, novelAnchorMarker) {
		t.Fatalf("script_md action-only page mismatch: %+v", giMD2)
	}
	resMD2, _, _, abMD2 := callPreview(downstreamScriptMDFixture, 3, slMD2)
	if !strings.Contains(resMD2.Zh, "孤舟缓缓没入浓雾") || !strings.Contains(resMD2.Zh, novelAnchorMarker) || abMD2 == "" {
		t.Fatalf("script_md action-only preview mismatch: zh=%q anchor=%q", resMD2.Zh, abMD2)
	}

	// 3. script_triangle: orderedComicText=true, Extra preserves 【本页主画面，勿印成字】 from △/▲ without printing as text.
	slTri0 := BatchSlidePlan{Index: 0, Layout: "SB-006", CharacterIDs: []string{"lin"}, SceneID: "dock"}
	bTri, itTri := makeBatch(downstreamTriangleFixture, []BatchSlidePlan{slTri0, {Index: 1, Layout: "SB-003"}, {Index: 2, Layout: "SB-007"}})
	giTri0 := buildSlideGenerateItem(bTri, itTri, 0, "")
	if !giTri0.orderedComicText || !strings.Contains(giTri0.Extra, eventMarker) || !strings.Contains(giTri0.Extra, "暴雨拍打木栈道") || strings.Contains(giTri0.Theme, "暴雨拍打木栈道") {
		t.Fatalf("script_triangle P1 generate item mismatch: %+v", giTri0)
	}
	resTri0, editTri0, _, _ := callPreview(downstreamTriangleFixture, 3, slTri0)
	if !strings.Contains(resTri0.Zh, "暴雨拍打木栈道") || !strings.Contains(editTri0, eventMarker) || strings.Index(resTri0.Zh, eventMarker) >= strings.Index(resTri0.Zh, "主题：") {
		t.Fatalf("script_triangle P1 preview mismatch: zh=%q edit=%q", resTri0.Zh, editTri0)
	}

	// 4. prose: non-ordered mode, Theme preserved, dialogue lettering + anchorBlock included in both runner & preview.
	slProse0 := BatchSlidePlan{
		Index:             0,
		Layout:            "SB-006",
		Theme:             "暴雨夜青石码头，浅色风衣的林遥奔至栈道尽头望着离岸乌篷船。",
		CharacterIDs:      []string{"lin"},
		SceneID:           "dock",
		OnScreenDialogues: []SlideOnScreenDialogue{{CharacterID: "lin", CharacterName: "林遥", Line: "船已经开了！"}},
	}
	bProse, itProse := makeBatch(downstreamProseFixture, []BatchSlidePlan{slProse0})
	giProse0 := buildSlideGenerateItem(bProse, itProse, 0, "")
	if giProse0.orderedComicText || !strings.Contains(giProse0.Theme, "暴雨夜青石码头") || !strings.Contains(giProse0.Extra, "船已经开了！") || !strings.Contains(giProse0.Extra, novelAnchorMarker) {
		t.Fatalf("prose generate item mismatch: %+v", giProse0)
	}
	resProse0, _, _, abProse0 := callPreview(downstreamProseFixture, 1, slProse0)
	if !strings.Contains(resProse0.Zh, "暴雨夜青石码头") || !strings.Contains(resProse0.Zh, "船已经开了！") || !strings.Contains(resProse0.Zh, novelAnchorMarker) || abProse0 == "" {
		t.Fatalf("prose preview mismatch: zh=%q anchor=%q", resProse0.Zh, abProse0)
	}

	// 5. Retry helper restores missing visual staging before 主题： for script_md without duplicating it.
	r := srv.xhsBatch()
	rawPrompt := "图型：中央大格。\n\n" + prompt.ComicTextBlock("内心独白（林遥）：「我赶到的时候，船已经开了。」")
	specMeta, _ := json.Marshal(map[string]any{"prompt": rawPrompt})
	im := store.Image{ID: "im_retry_md", Idx: 0, Prompt: rawPrompt, Meta: specMeta, Status: "failed"}
	if err := srv.DB.InsertRun(&store.Run{ID: "run_retry_md", Mode: "canvas", Dir: t.TempDir(), Status: "failed"}, []store.Image{im}); err != nil {
		t.Fatal(err)
	}
	r.refreshFailedImageForRetry(bMD, itMD, im)
	updatedImg, err := srv.DB.GetImage(im.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(updatedImg.Prompt, eventMarker) != 1 || strings.Index(updatedImg.Prompt, eventMarker) >= strings.Index(updatedImg.Prompt, "主题：") {
		t.Fatalf("retry must restore visual staging before 主题： exactly once: %s", updatedImg.Prompt)
	}
	r.refreshFailedImageForRetry(bMD, itMD, updatedImg)
	updatedImg2, _ := srv.DB.GetImage(im.ID)
	if strings.Count(updatedImg2.Prompt, eventMarker) != 1 {
		t.Fatalf("second retry must not duplicate visual staging: %s", updatedImg2.Prompt)
	}
}

func TestDownstreamChapterRefreshAll4Formats(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	r, h := srv.xhsBatch(), srv.Handler()

	seedBatch := func(id, src string, slides []BatchSlidePlan) *XHSBatchDoc {
		t.Helper()
		b := &XHSBatchDoc{
			ID:           id,
			WorkflowKind: WorkflowKindNovelPromo,
			CanvasID:     "cv_1",
			NodeID:       "dir_1",
			Status:       "completed",
			NovelBible: &NovelBible{
				ID:            "kit_dock",
				ShotLookNotes: []string{"第3行：林遥(lin) → look_rain"},
				Characters: []NovelCharacter{
					{ID: "lin", Name: "林遥"},
					{ID: "zhou", Name: "周叔"},
					{ID: "captain", Name: "船老大"},
				},
			},
			Items: []BatchTopicItem{{
				ID:            "ep",
				Enabled:       true,
				Topic:         "雨夜渡口",
				ImageCount:    len(slides),
				Status:        "done",
				SourceExcerpt: src,
				PlanSlides:    slides,
			}},
		}
		r.mu.Lock()
		err := r.saveDocLocked(b)
		r.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	patchSource := func(b *XHSBatchDoc, src string) map[string]any {
		t.Helper()
		in := chapterRefreshRequest{
			CanvasID:  b.CanvasID,
			NodeID:    b.NodeID,
			TopicID:   "ep",
			UpdatedAt: b.UpdatedAt,
			Source:    &src,
		}
		rr := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/batch/"+b.ID+"/chapter", in)
		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", rr.Code, rr.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. script_md -> script_md: diffs cleanly, updates changed page + bindSlide, preserves unchanged page & image.
	scMD := parseNovelScript(downstreamScriptMDFixture, 3)
	bMD := seedBatch("ref_md", downstreamScriptMDFixture, []BatchSlidePlan{
		{Index: 0, Theme: scMD.pageTopic(0), ImageID: "img1", Layout: "SB-006"},
		{Index: 1, Theme: scMD.pageTopic(1), ImageID: "img2", Layout: "SB-003"},
		{Index: 2, Theme: scMD.pageTopic(2), ImageID: "img3", Layout: "SB-007"},
	})
	revisedMD := strings.Replace(downstreamScriptMDFixture, "明天再来吧。", "明早卯时再来吧。", 1)
	resMD := patchSource(bMD, revisedMD)
	if resMD["needsReplan"] == true {
		t.Fatalf("script_md in-format refresh should not set needsReplan: %+v", resMD)
	}
	gotMD, _ := r.loadDoc(bMD.ID)
	if len(gotMD.NovelBible.ShotLookNotes) != 0 {
		t.Fatalf("expected stale ShotLookNotes cleared")
	}
	if !strings.Contains(gotMD.Items[0].PlanSlides[1].Theme, "明早卯时再来吧。") || gotMD.Items[0].PlanSlides[1].ImageID != "img2" {
		t.Fatalf("script_md P2 refresh failed: %+v", gotMD.Items[0].PlanSlides[1])
	}
	if len(gotMD.Items[0].PlanSlides[1].OnScreenDialogues) != 2 || gotMD.Items[0].PlanSlides[1].OnScreenDialogues[0].Line != "明早卯时再来吧。" {
		t.Fatalf("script_md P2 dialogues not rebound: %+v", gotMD.Items[0].PlanSlides[1].OnScreenDialogues)
	}
	changedMD, _ := resMD["changedPages"].([]any)
	if len(changedMD) != 1 || int(changedMD[0].(float64)) != 2 {
		t.Fatalf("expected only page 2 changed for script_md, got %+v", resMD["changedPages"])
	}

	// 2. script_triangle -> script_triangle: diffs cleanly and rebinds OS + 【音效】.
	scTri := parseNovelScript(downstreamTriangleFixture, 3)
	bTri := seedBatch("ref_tri", downstreamTriangleFixture, []BatchSlidePlan{
		{Index: 0, Theme: scTri.pageTopic(0), ImageID: "t1", Layout: "SB-006"},
		{Index: 1, Theme: scTri.pageTopic(1), ImageID: "t2", Layout: "SB-003"},
		{Index: 2, Theme: scTri.pageTopic(2), ImageID: "t3", Layout: "SB-007"},
	})
	revisedTri := strings.Replace(downstreamTriangleFixture, "船已经开了。", "渡船已经离岸了。", 1)
	resTri := patchSource(bTri, revisedTri)
	changedTri, _ := resTri["changedPages"].([]any)
	if len(changedTri) != 1 || int(changedTri[0].(float64)) != 1 {
		t.Fatalf("expected only page 1 changed for script_triangle, got %+v", resTri["changedPages"])
	}
	gotTri, _ := r.loadDoc(bTri.ID)
	if len(gotTri.Items[0].PlanSlides[0].OnScreenDialogues) != 1 || gotTri.Items[0].PlanSlides[0].OnScreenDialogues[0].Line != "我赶到的时候，渡船已经离岸了。" {
		t.Fatalf("script_triangle P1 OS not rebound: %+v", gotTri.Items[0].PlanSlides[0].OnScreenDialogues)
	}

	// 3. prose -> prose (and script_md -> prose): 200 OK with changedPages: [] and needsReplan: true, never HTTP 400!
	bProse := seedBatch("ref_prose", downstreamProseFixture, []BatchSlidePlan{
		{Index: 0, Theme: "旧分镜1", ImageID: "p1", PromptOverride: "手改1"},
		{Index: 1, Theme: "旧分镜2", ImageID: "p2"},
	})
	revisedProse := downstreamProseFixture + "\n她点点头，转身走回长街。"
	resProse := patchSource(bProse, revisedProse)
	if resProse["needsReplan"] != true {
		t.Fatalf("prose refresh must return needsReplan=true: %+v", resProse)
	}
	if cp, ok := resProse["changedPages"].([]any); !ok || len(cp) != 0 {
		t.Fatalf("prose refresh must return empty changedPages [], got %#v", resProse["changedPages"])
	}
	if strings.TrimSpace(asString(resProse["message"])) == "" {
		t.Fatalf("prose refresh must include user-facing message: %+v", resProse)
	}
	gotProse, _ := r.loadDoc(bProse.ID)
	if gotProse.Items[0].SourceExcerpt != revisedProse || gotProse.Items[0].PlanSlides[0].ImageID != "p1" || gotProse.Items[0].PlanSlides[0].PromptOverride != "手改1" || len(gotProse.NovelBible.ShotLookNotes) != 0 {
		t.Fatalf("prose refresh must save source, clear ShotLookNotes, and preserve slides: %+v", gotProse)
	}

	// 4. Format switch: script_md -> prose returns 200 OK + needsReplan=true.
	resMDToProse := patchSource(gotMD, downstreamProseFixture)
	if resMDToProse["needsReplan"] != true {
		t.Fatalf("script_md -> prose switch must return needsReplan=true: %+v", resMDToProse)
	}

	// 5. Format switch: prose -> script_md returns 200 OK + needsReplan=true and binds dialogues cleanly.
	gotProse2, _ := r.loadDoc(bProse.ID)
	resProseToMD := patchSource(gotProse2, downstreamScriptMDFixture)
	if resProseToMD["needsReplan"] != true {
		t.Fatalf("prose -> script_md switch must return needsReplan=true: %+v", resProseToMD)
	}
	gotSwitched, _ := r.loadDoc(bProse.ID)
	if gotSwitched.Items[0].SourceExcerpt != downstreamScriptMDFixture || len(gotSwitched.Items[0].PlanSlides[0].OnScreenDialogues) == 0 {
		t.Fatalf("prose -> script_md did not save or bind dialogues: %+v", gotSwitched.Items[0])
	}
}

func TestDownstreamScriptTimelineAndInspectAll4Formats(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	r, h := srv.xhsBatch(), srv.Handler()
	bible := makeDownstreamBible()

	// 1. script_md: [VO] named -> char voice, [VO] unnamed -> narrator, [OS] named -> char voice,
	//    [SFX] -> OnScreenSFX (not spoken), bare actions / 场景： never spoken, P3 action-only stays silent hold.
	itMD := BatchTopicItem{
		ID:            "ep_md",
		Topic:         "雨夜码头",
		SourceExcerpt: downstreamScriptMDFixture,
		PlanSlides:    make([]BatchSlidePlan, 3),
	}
	tlMD, _, nMD, err := scriptTimeline(&XHSBatchDoc{ID: "b_md"}, itMD, scriptCast(bible, nil), scriptMediaOptions{})
	if err != nil {
		t.Fatalf("script_md timeline failed: %v", err)
	}
	if nMD != 4 {
		t.Fatalf("expected 4 spoken beats (VO lin, VO narrator, dialogue zhou, OS captain), got %d: %+v", nMD, tlMD.Shots)
	}
	if len(tlMD.Shots[0].Beats) != 2 || len(tlMD.Shots[1].Beats) != 2 || len(tlMD.Shots[2].Beats) != 0 {
		t.Fatalf("unexpected per-shot beat distribution for script_md: %+v", tlMD.Shots)
	}
	// Shot 0 beat 0: [VO] 林遥：... -> character voice lin, clean text without prefix.
	b00 := tlMD.Shots[0].Beats[0]
	if b00.SpeakerRole != "character" || b00.CharacterID != "lin" || b00.VoiceID != "voice_lin" || b00.Text != "我赶到的时候，船已经开了。" {
		t.Fatalf("[VO] named character routing failed: %+v", b00)
	}
	// Shot 0 beat 1: [VO] 雨越下越大。 -> narrator voice (auto-bound to lead 林遥 via 人物：林遥（我；...）).
	b01 := tlMD.Shots[0].Beats[1]
	if b01.SpeakerRole != "narrator" || b01.VoiceID != "voice_lin" || b01.Text != "雨越下越大。" {
		t.Fatalf("[VO] unnamed narrator routing failed: %+v", b01)
	}
	// Shot 0 SFX captured in OnScreenSFX, not spoken.
	if len(tlMD.Shots[0].OnScreenSFX) != 1 || !strings.Contains(tlMD.Shots[0].OnScreenSFX[0], "哗啦") {
		t.Fatalf("script_md [SFX] must feed OnScreenSFX: %+v", tlMD.Shots[0].OnScreenSFX)
	}
	// Shot 1 beat 0: 周叔 dialogue; beat 1: [OS] 船老大 -> captain voice.
	b10, b11 := tlMD.Shots[1].Beats[0], tlMD.Shots[1].Beats[1]
	if b10.SpeakerRole != "character" || b10.CharacterID != "zhou" || b10.VoiceID != "voice_zhou" || b10.Text != "明天再来吧。" {
		t.Fatalf("script_md dialogue routing failed: %+v", b10)
	}
	if b11.SpeakerRole != "character" || b11.CharacterID != "captain" || b11.VoiceID != "voice_captain" || b11.Text != "解缆开船！" {
		t.Fatalf("script_md [OS] routing failed: %+v", b11)
	}
	// Verify NO stage directions leaked into any spoken beat.
	for _, sh := range tlMD.Shots {
		for _, bt := range sh.Beats {
			for _, forbidden := range []string{"林遥撑伞", "青石码头", "压低声音", "哗啦", "孤舟", "VO", "OS"} {
				if strings.Contains(bt.Text, forbidden) {
					t.Fatalf("stage direction/tag %q leaked into spoken beat: %+v", forbidden, bt)
				}
			}
		}
	}

	// 2. script_triangle: 角色名OS： -> character voice (or narrator fallback when uncast),
	//    【音效】 -> OnScreenSFX, △/▲ never spoken, P3 stays silent hold.
	itTri := BatchTopicItem{
		ID:            "ep_tri",
		Topic:         "雨夜码头",
		SourceExcerpt: downstreamTriangleFixture,
		PlanSlides:    make([]BatchSlidePlan, 3),
	}
	tlTri, _, nTri, err := scriptTimeline(&XHSBatchDoc{ID: "b_tri"}, itTri, scriptCast(bible, nil), scriptMediaOptions{Narrator: "voice:narr_custom"})
	if err != nil {
		t.Fatalf("script_triangle timeline failed: %v", err)
	}
	if nTri != 3 || len(tlTri.Shots[0].Beats) != 1 || len(tlTri.Shots[1].Beats) != 2 || len(tlTri.Shots[2].Beats) != 0 {
		t.Fatalf("unexpected script_triangle beats: n=%d shots=%+v", nTri, tlTri.Shots)
	}
	tb0 := tlTri.Shots[0].Beats[0]
	if tb0.SpeakerRole != "character" || tb0.CharacterID != "lin" || tb0.VoiceID != "voice_lin" || tb0.Text != "我赶到的时候，船已经开了。" {
		t.Fatalf("script_triangle 角色名OS routing failed: %+v", tb0)
	}
	if len(tlTri.Shots[0].OnScreenSFX) != 1 || !strings.Contains(tlTri.Shots[0].OnScreenSFX[0], "轰隆") {
		t.Fatalf("script_triangle 【音效】 must feed OnScreenSFX: %+v", tlTri.Shots[0].OnScreenSFX)
	}
	tb10, tb11 := tlTri.Shots[1].Beats[0], tlTri.Shots[1].Beats[1]
	if tb10.SpeakerRole != "character" || tb10.CharacterID != "zhou" || tb10.VoiceID != "voice_zhou" {
		t.Fatalf("script_triangle dialogue routing failed: %+v", tb10)
	}
	// Uncast 陌生路人OS falls back to narrator voice with clean text (no "陌生路人OS：").
	if tb11.SpeakerRole != "narrator" || tb11.VoiceID != "narr_custom" || tb11.Text != "今晚风浪太大了。" {
		t.Fatalf("script_triangle uncast OS fallback failed: %+v", tb11)
	}
	for _, sh := range tlTri.Shots {
		for _, bt := range sh.Beats {
			for _, forbidden := range []string{"△", "▲", "暴雨拍打", "乌篷船", "轰隆", "栈桥空无一人", "OS"} {
				if strings.Contains(bt.Text, forbidden) {
					t.Fatalf("triangle stage direction %q leaked into spoken beat: %+v", forbidden, bt)
				}
			}
		}
	}

	// 3. prose: deterministic slide-beat timeline, zero LLM calls, 100% consistent inspect signature.
	proseDoc := &XHSBatchDoc{
		ID:           "batch_prose_media",
		Title:        "雨夜渡口",
		WorkflowKind: WorkflowKindNovelPromo,
		NovelBible:   bible,
		Items: []BatchTopicItem{{
			ID:            "ep_prose",
			Topic:         "雨夜渡口",
			Enabled:       true,
			SourceExcerpt: downstreamProseFixture,
			PlanSlides: []BatchSlidePlan{
				{
					Index:             0,
					Theme:             "暴雨夜青石码头，林遥看着周叔低声喊：「船已经开了！」",
					CharacterIDs:      []string{"lin", "zhou"},
					OnScreenDialogues: []SlideOnScreenDialogue{{CharacterID: "lin", CharacterName: "林遥", Line: "船已经开了！"}},
					OnScreenSFX:       []string{"哗啦"},
				},
				{
					Index:             1,
					Theme:             "周叔提着旧灯笼挡在石阶前，劝她先回去。",
					CharacterIDs:      []string{"zhou"},
					OnScreenDialogues: []SlideOnScreenDialogue{{CharacterName: "周叔", Line: "明早再来吧。"}},
				},
			},
		}},
	}
	r.mu.Lock()
	if err := r.saveDocLocked(proseDoc); err != nil {
		r.mu.Unlock()
		t.Fatal(err)
	}
	r.mu.Unlock()

	// Call inspect 5 times and verify HTTP 200, beat count, character voice routing, and identical signature.
	var firstSig string
	for attempt := 0; attempt < 5; attempt++ {
		rec := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/video/script-media", map[string]any{
			"batchId": proseDoc.ID,
			"topicId": "ep_prose",
			"action":  "inspect",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("prose inspect failed (attempt %d): %d %s", attempt, rec.Code, rec.Body.String())
		}
		var resp struct {
			Lines     int                `json:"lines"`
			Pages     int                `json:"pages"`
			Signature string             `json:"signature"`
			Cast      []scriptCastMember `json:"cast"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Pages != 2 || resp.Lines < 3 || resp.Signature == "" {
			t.Fatalf("unexpected prose inspect response: %+v", resp)
		}
		if firstSig == "" {
			firstSig = resp.Signature
		} else if resp.Signature != firstSig {
			t.Fatalf("prose inspect signature is non-deterministic: %s vs %s", firstSig, resp.Signature)
		}
	}

	tlProse, _, _, err := scriptTimeline(proseDoc, proseDoc.Items[0], scriptCast(bible, nil), scriptMediaOptions{})
	if err != nil {
		t.Fatalf("prose scriptTimeline failed: %v", err)
	}
	if len(tlProse.Shots[0].OnScreenSFX) != 1 || tlProse.Shots[0].OnScreenSFX[0] != "哗啦" {
		t.Fatalf("prose OnScreenSFX not copied to shot: %+v", tlProse.Shots[0].OnScreenSFX)
	}
	foundZhou := false
	for _, bt := range tlProse.Shots[1].Beats {
		if bt.SpeakerRole == "character" && bt.CharacterID == "zhou" && bt.VoiceID == "voice_zhou" && bt.Text == "明早再来吧。" {
			foundZhou = true
		}
	}
	if !foundZhou {
		t.Fatalf("prose OnScreenDialogues did not route to character voice zhou: %+v", tlProse.Shots[1].Beats)
	}

	// 4. prose with empty/unplanned PlanSlides returns friendly 400 telling user to plan storyboard first.
	_, _, _, errEmpty := scriptTimeline(&XHSBatchDoc{ID: "b_empty"}, BatchTopicItem{
		ID:            "ep_empty",
		SourceExcerpt: downstreamProseFixture,
		PlanSlides:    []BatchSlidePlan{{Index: 0}, {Index: 1}},
	}, scriptCast(bible, nil), scriptMediaOptions{})
	if errEmpty == nil || !strings.Contains(errEmpty.Error(), "请先规划本章分镜") {
		t.Fatalf("expected friendly 400 for unplanned prose slides, got: %v", errEmpty)
	}
}
