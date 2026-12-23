package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func makeTestSolidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestNovelPromoDualTrackConsistencyAndRefBudget(t *testing.T) {
	bible := NormalizeNovelBible(&NovelBible{
		Title:        "烬雪断簪录",
		Genre:        "古风悬疑",
		WorldSummary: "冬夜皇城朱墙白雪，冷暖烛光对比",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "沈清秋", RoleTag: "女主", Appearance: "素白旧袄黑发木簪", RefSpecs: []generateItemRef{{Path: "/tmp/c1.png"}}},
			{ID: "char_2", Name: "谢危楼", RoleTag: "男主", Appearance: "玄黑飞鱼大氅银冠泪痣", RefSpecs: []generateItemRef{{Path: "/tmp/c2.png"}}},
			{ID: "char_3", Name: "先太子", RoleTag: "反派", Appearance: "银甲染血披风", RefSpecs: []generateItemRef{{Path: "/tmp/c3.png"}}},
			{ID: "char_4", Name: "小宫女", RoleTag: "配角", Appearance: "青绿双丫髻宫装", RefSpecs: []generateItemRef{{Path: "/tmp/c4.png"}}},
		},
		Props: []NovelProp{
			{ID: "prop_1", Name: "青玉断簪", Description: "半截雕凤青玉发簪", RefSpecs: []generateItemRef{{Path: "/tmp/p1.png"}}},
			{ID: "prop_2", Name: "密诏火漆信", Description: "麒麟火漆泛黄密函"}, // text-only prop (no ref image)
			{ID: "prop_3", Name: "玄铁长刀", Description: "寒光狭长绣春刀", RefSpecs: []generateItemRef{{Path: "/tmp/p3.png"}}},
			{ID: "prop_4", Name: "铜手炉", Description: "雕花紫铜小手炉", RefSpecs: []generateItemRef{{Path: "/tmp/p4.png"}}},
		},
		Scenes: []NovelScene{
			{ID: "scene_1", Name: "冷宫偏殿", Description: "残窗风雪孤烛摇曳", RefSpecs: []generateItemRef{{Path: "/tmp/s1.png"}}},
			{ID: "scene_2", Name: "朱雀长廊", Description: "朱红宫柱积雪宫灯", RefSpecs: []generateItemRef{{Path: "/tmp/s2.png"}}},
		},
	})

	// 1. Only char_1 + prop_1 + prop_2 (text-only) + scene_1 appear: char_2/char_3/scene_2 MUST NOT leak!
	sl1 := BatchSlidePlan{
		Index:        1,
		Role:         "body",
		VisualKind:   "comic_panel",
		CharacterIDs: []string{"沈清秋"}, // test name-based resolution too!
		PropIDs:      []string{"prop_1", "prop_2"},
		SceneID:      "scene_1",
	}
	specs1, anchor1 := assembleNovelSlideRefsAndAnchors(bible, sl1, 1, IPRefModeAll)
	if len(specs1) != 3 {
		t.Fatalf("expected exactly 3 refSpecs (char_1 + prop_1 + scene_1), got %d: %+v", len(specs1), specs1)
	}
	if specs1[0].Role != "角色长相" || specs1[1].Role != "服装道具" || specs1[2].Role != "场景氛围" {
		t.Fatalf("unexpected ref roles: %+v", specs1)
	}
	if strings.Contains(anchor1, "谢危楼") || strings.Contains(anchor1, "先太子") || strings.Contains(anchor1, "朱雀长廊") {
		t.Fatalf("off-stage entities leaked into slide anchor: %s", anchor1)
	}
	if !strings.Contains(anchor1, "沈清秋") || !strings.Contains(anchor1, "青玉断簪") || !strings.Contains(anchor1, "密诏火漆信") || !strings.Contains(anchor1, "冷宫偏殿") {
		t.Fatalf("missing expected on-stage entities (including text-only prop_2) in anchor: %s", anchor1)
	}

	// 2. Crowded panel with 4 chars + 3 props + 1 scene: strictly capped to 6 visual refs (3 chars + 2 props + 1 scene).
	slCrowded := BatchSlidePlan{
		Index:        2,
		Role:         "body",
		VisualKind:   "comic_panel",
		CharacterIDs: []string{"char_1", "char_2", "char_3", "char_4"},
		PropIDs:      []string{"prop_1", "prop_3", "prop_4"},
		SceneID:      "scene_2",
	}
	specsCrowded, _ := assembleNovelSlideRefsAndAnchors(bible, slCrowded, 2, IPRefModeAll)
	if len(specsCrowded) != 6 {
		t.Fatalf("expected 6-slot ref cap (3 chars + 2 props + 1 scene), got %d: %+v", len(specsCrowded), specsCrowded)
	}
	if specsCrowded[5].Path != "/tmp/s2.png" || specsCrowded[5].Role != "场景氛围" {
		t.Fatalf("slot 6 should be scene_2, got %+v", specsCrowded[5])
	}
}

func TestNovelPromoEndToEndAnalyzeAssetSheetHybridPlanAndLongstrip(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	// Seed hybrid layouts (social card, IP relationship map, 4-panel comic, cliffhanger card, and IP-002 character sheet) into test pack.
	hybridLayouts := `[
		{"id":"SC-001","category":"social-card","name":"上文下图社媒卡","prompt_zh":"上方主标题，下方主题画面。"},
		{"id":"SC-014","category":"social-card","name":"留白驱动主视觉信息卡","prompt_zh":"大留白悬念排版。"},
		{"id":"SB-002","category":"comic-storyboard","name":"四格起承转合","prompt_zh":"四格漫画分镜起承转合。"},
		{"id":"IP-002","category":"ip-character","name":"角色形象三视图基准图","prompt_zh":"角色正侧背三视图定妆基准卡。"},
		{"id":"IP-008","category":"ip-character","name":"IP角色关系卡","prompt_zh":"核心人物关系连接图鉴。"},
		{"id":"IG-002","category":"infographic","name":"中心主图标注信息图","prompt_zh":"中心主体配结构化标注信息图。"}
	]`
	_ = os.WriteFile(filepath.Join(srv.PackDir, "references", "layouts.json"), []byte(hybridLayouts), 0o644)
	if loadedPack, lErr := resources.Load(srv.PackDir); lErr == nil {
		resources.SetCurrent(loadedPack)
	}

	samplePNG := makeTestSolidPNG(t, 600, 800, color.RGBA{R: 218, G: 185, B: 152, A: 255})
	b64PNG := base64.StdEncoding.EncodeToString(samplePNG)

	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			if len(req.Messages) > 0 {
				sysMsg = req.Messages[0].Content
			}
			var reply string
			switch {
			case strings.Contains(sysMsg, "一致性设定圣经"):
				reply = `{
					"bible": {
						"title": "烬雪断簪录",
						"genre": "古风悬疑言情",
						"worldSummary": "架空冬夜皇城，朱墙白雪与孤烛暖光交织",
						"characters": [
							{"id":"char_1","name":"沈清秋","roleTag":"女主","appearance":"素白交领旧袄，乌发木簪，清冷丹凤眼"},
							{"id":"char_2","name":"谢危楼","roleTag":"男主","appearance":"玄黑飞鱼大氅，银冠高束墨发，左眼下泪痣"}
						],
						"props": [
							{"id":"prop_1","name":"青玉断簪","description":"断成两截的雕凤青玉发簪"}
						],
						"scenes": [
							{"id":"scene_1","name":"冷宫偏殿","description":"残窗风雪孤烛摇曳的古风偏殿"}
						]
					},
					"episodes": [
						{
							"topic": "被废冷宫第三年，昔日被我折簪逐走的死对头成了摄政掌印",
							"angle": "徒手入炭火夺回青玉断簪",
							"sourceExcerpt": "雪夜谢危楼闯入冷宫偏殿丢下密诏，沈清秋欲烧青玉断簪，谢危楼徒手夺簪滴血。",
							"cliffhanger": "殿门忽然被撞开，先太子踏风雪而入……",
							"imageCount": 4
						}
					]
				}`
			case strings.Contains(sysMsg, "小说漫画推文分镜导演"):
				if len(req.Messages) < 2 || !strings.Contains(req.Messages[len(req.Messages)-1].Content, "冷宫偏殿全场指定造型") {
					t.Error("reader look selection missing from storyboard prompt")
				}
				reply = `{
					"style": "FA-002",
					"styleReason": "手绘水彩质感契合古风",
					"slides": [
						{"role":"cover","visualKind":"cover","layout":"SC-001","title":"悬念封面","theme":"被废冷宫第三年，死对头带锦衣卫撞开了我的门","characterIds":["char_1","char_2"],"sceneId":"scene_1"},
						{"role":"body","visualKind":"world_map","layout":"IP-008","title":"人物宿怨图鉴","theme":"废后沈清秋 vs 摄政掌印谢危楼：三年前折簪逐京之仇","characterIds":["char_1","char_2"],"propIds":["prop_1"]},
						{"role":"body","visualKind":"comic_panel","layout":"SB-002","title":"炭火夺簪四格","theme":"我把半截青玉断簪搁上火盆，谢危楼瞳孔骤缩徒手伸入炭火攥住断簪","characterIds":["char_1","char_2"],"propIds":["prop_1"],"sceneId":"scene_1"},
						{"role":"summary","visualKind":"cliffhanger","layout":"SC-014","title":"断章惊变","theme":"殿外铜锣骤响，本该死在边关的人踏入火光之中……未完待续","characterIds":["char_1"],"sceneId":"scene_1"}
					]
				}`
			default:
				reply = `{"titles":["被废冷宫第三年，死对头竟徒手进火盆替我捡断簪！"],"content":"大雪封宫第三夜，所有人都以为谢危楼是来赐死我的……最后殿门撞开那一刻鸡皮疙瘩起来了！","tags":["小说推文","漫画推文","古言悬疑"]}`
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
			})
		case strings.HasSuffix(r.URL.Path, "/images/generations"), strings.HasSuffix(r.URL.Path, "/images/edits"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"b64_json": b64PNG}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mockAPI.Close)

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mocknovel",
			Name:    "MockNovel",
			Kind:    "openai",
			Purpose: "both",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models: []settings.Model{
				{ID: "txt-1", Label: "Txt 1", Kind: "text"},
				{ID: "img-1", Label: "Img 1", Kind: "image", CanRefImage: true},
			},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mocknovel", "sk-test")

	srv.xhsBatch().pollInterval = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.xhsBatch().SetParentContext(ctx)
	h := srv.Handler()

	// 1. Built-in templates must expose tpl_novel_promo_studio.
	rrTpl := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/template", nil)
	if rrTpl.Code != 200 || !strings.Contains(rrTpl.Body.String(), "tpl_novel_promo_studio") {
		t.Fatalf("expected tpl_novel_promo_studio in /api/docs/template, got %d %s", rrTpl.Code, rrTpl.Body.String())
	}

	// 2. Analyze novel text -> returns structured NovelBible + Episode outlines.
	rrAnalyze := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/analyze", map[string]any{
		"title":             "烬雪断簪录",
		"text":              "大雪封宫的第三夜，新任掌印谢危楼带锦衣卫撞开了冷宫偏殿的残门。所有人都以为他是来赐死我这个废后沈清秋的，我摸出那半截青玉断簪搁在火盆边缘……",
		"splitMode":         "single",
		"defaultImageCount": 4,
		"narrativePov":      "first_person",
		"modelRef":          "mocknovel:txt-1",
	})
	if rrAnalyze.Code != 200 {
		t.Fatalf("novel analyze failed: %d %s", rrAnalyze.Code, rrAnalyze.Body.String())
	}
	var analyzeOut struct {
		Bible    NovelBible       `json:"bible"`
		Episodes []BatchTopicItem `json:"episodes"`
	}
	if err := json.Unmarshal(rrAnalyze.Body.Bytes(), &analyzeOut); err != nil {
		t.Fatal(err)
	}
	if len(analyzeOut.Bible.Characters) != 2 || len(analyzeOut.Bible.Props) != 1 || len(analyzeOut.Bible.Scenes) != 1 || len(analyzeOut.Episodes) != 1 {
		t.Fatalf("unexpected analyze output: %+v", analyzeOut)
	}

	// 3. Save & list custom NovelBible CRUD.
	rrSaveBible := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bibles", analyzeOut.Bible)
	if rrSaveBible.Code != 200 {
		t.Fatalf("save bible failed: %d %s", rrSaveBible.Code, rrSaveBible.Body.String())
	}

	// 4. Generate an empty-stage Scene anchor image and a Character turnaround image.
	rrSceneImg := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/asset-image", map[string]any{
		"kind":         "scene",
		"id":           "scene_1",
		"name":         "冷宫偏殿",
		"description":  "残窗风雪孤烛摇曳",
		"worldSummary": analyzeOut.Bible.WorldSummary,
		"style":        "FA-002",
		"modelRef":     "mocknovel:img-1",
	})
	if rrSceneImg.Code != 200 {
		t.Fatalf("scene asset-image failed: %d %s", rrSceneImg.Code, rrSceneImg.Body.String())
	}
	var sceneAssetOut struct {
		RunID   string          `json:"runId"`
		RefSpec generateItemRef `json:"refSpec"`
	}
	_ = json.Unmarshal(rrSceneImg.Body.Bytes(), &sceneAssetOut)
	if sceneAssetOut.RefSpec.Path == "" || sceneAssetOut.RefSpec.Role != "场景氛围" {
		t.Fatalf("unexpected scene refSpec: %+v", sceneAssetOut.RefSpec)
	}
	sceneImgs, _ := srv.DB.Images(sceneAssetOut.RunID)
	if len(sceneImgs) == 0 || !strings.Contains(sceneImgs[0].Prompt, "无人空镜") {
		t.Fatalf("expected empty-stage guardrail in scene prompt, got %+v", sceneImgs)
	}
	analyzeOut.Bible.Scenes[0].RefSpecs = []generateItemRef{sceneAssetOut.RefSpec}

	analyzeOut.Bible.ShotLookNotes = []string{"冷宫偏殿全场指定造型：沈清秋(char_1) → 常服(look_1)"}
	// 5. Start Novel Promo batch in plan_first + hybrid_promo mode -> pauses after hybrid storyboard planning!
	rrStart := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/start", map[string]any{
		"title":          "烬雪断簪录",
		"workflowKind":   "novel_promo",
		"formatStrategy": "hybrid_promo",
		"novelBible":     analyzeOut.Bible,
		"gateMode":       "plan_first",
		"styleStrategy":  "single",
		"visualConfig":   map[string]any{"modelRef": "mocknovel:img-1", "style1": "FA-002", "ratio": "3:4", "resolution": "1k"},
		"copyConfig":     map[string]any{"platform": "xiaohongshu", "tone": "悬念沉浸", "modelRef": "mocknovel:txt-1"},
		"items":          analyzeOut.Episodes,
	})
	if rrStart.Code != 200 {
		t.Fatalf("start novel promo batch failed: %d %s", rrStart.Code, rrStart.Body.String())
	}
	var startOut struct {
		Batch XHSBatchDoc `json:"batch"`
	}
	_ = json.Unmarshal(rrStart.Body.Bytes(), &startOut)
	batchID := startOut.Batch.ID

	plannedDoc := waitForBatchStatus(t, srv, batchID, "paused_plan_review")
	slides := plannedDoc.Items[0].PlanSlides
	if len(slides) != 4 {
		t.Fatalf("expected 4 hybrid slides, got %d: %+v", len(slides), slides)
	}
	// Verify immersive hybrid_promo remaps any stray IP-008 relationship diagram to an immersive comic layout (#327).
	wantLayouts := []string{"SC-001", "SB-002", "SB-002", "SC-014"}
	for i, wl := range wantLayouts {
		if slides[i].Layout != wl {
			t.Fatalf("slide %d expected layout %q, got %q", i, wl, slides[i].Layout)
		}
	}

	// 6. Resume to generate all 4 slides + novel promo copy + post assembly.
	rrResume := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/resume", nil)
	if rrResume.Code != 200 {
		t.Fatalf("resume failed: %d %s", rrResume.Code, rrResume.Body.String())
	}
	doneDoc := waitForBatchStatus(t, srv, batchID, "completed")
	if doneDoc.Items[0].Status != "done" || doneDoc.Items[0].PostID == "" {
		t.Fatalf("expected episode completed with post, got %+v", doneDoc.Items[0])
	}
	// Slide 4 (idx=3, "断章惊变") only had char_1 ("沈清秋") + scene_1 ("冷宫偏殿") on stage —
	// verify its persisted Prompt & Refs included scene_1 + 沈清秋 and did NOT inject off-stage 谢危楼!
	runImgs, _ := srv.DB.Images(doneDoc.Items[0].RunID)
	if len(runImgs) != 4 {
		t.Fatalf("expected 4 generated images in run, got %d", len(runImgs))
	}
	slide4Img := runImgs[3]
	if !strings.Contains(slide4Img.Prompt, "沈清秋") || strings.Contains(slide4Img.Prompt, "谢危楼") {
		t.Fatalf("slide 4 consistency filter failed (expected 沈清秋 only, no 谢危楼): %s", slide4Img.Prompt)
	}
	var slide4Spec jobs.Spec
	_ = json.Unmarshal(slide4Img.Meta, &slide4Spec)
	if !slices.Contains(slide4Spec.Refs, sceneAssetOut.RefSpec.Path) {
		t.Fatalf("expected slide 4 to bind scene_1 ref %q, got %+v", sceneAssetOut.RefSpec.Path, slide4Spec.Refs)
	}
	// Slide 2 (idx=1, IP-008 relationship map) did NOT set sceneId — verify scene_1 ref did NOT leak into Slide 2!
	var slide2Spec jobs.Spec
	_ = json.Unmarshal(runImgs[1].Meta, &slide2Spec)
	if slices.Contains(slide2Spec.Refs, sceneAssetOut.RefSpec.Path) {
		t.Fatalf("expected slide 2 (world_map without sceneId) NOT to include scene_1 ref, got %+v", slide2Spec.Refs)
	}

	// 7. Export vertical webtoon long-strip image + 设定圣经.json + 推文文案.txt!
	exportDir := t.TempDir()
	rrStrip := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/"+batchID+"/export-longstrip", map[string]any{
		"dest":   exportDir,
		"width":  1000,
		"format": "jpg",
	})
	if rrStrip.Code != 200 {
		t.Fatalf("export-longstrip failed: %d %s", rrStrip.Code, rrStrip.Body.String())
	}
	var stripOut struct {
		Dir   string   `json:"dir"`
		Count int      `json:"count"`
		Files []string `json:"files"`
	}
	_ = json.Unmarshal(rrStrip.Body.Bytes(), &stripOut)
	if stripOut.Count != 1 || len(stripOut.Files) != 1 {
		t.Fatalf("unexpected longstrip result: %+v", stripOut)
	}
	rawStrip, err := os.ReadFile(stripOut.Files[0])
	if err != nil {
		t.Fatalf("read exported longstrip: %v", err)
	}
	decodedStrip, _, err := image.Decode(bytes.NewReader(rawStrip))
	if err != nil {
		t.Fatalf("decode exported longstrip: %v", err)
	}
	if decodedStrip.Bounds().Dx() != 1000 || decodedStrip.Bounds().Dy() < 4000 {
		t.Fatalf("unexpected stitched strip dimensions: %dx%d", decodedStrip.Bounds().Dx(), decodedStrip.Bounds().Dy())
	}
	if _, err := os.Stat(filepath.Join(stripOut.Dir, "设定圣经.json")); err != nil {
		t.Fatalf("expected 设定圣经.json in export root: %v", err)
	}
}

func TestNovelBookUnstructuredSlicingSearchAndIncrementalBible(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	// 1. Build a completely UNSTRUCTURED plain-text novel (~65,000 chars, ZERO chapter headings,
	// including a giant 11,000-char single-line paragraph with no newlines) + a unique plot keyword in the middle.
	var sb strings.Builder
	for i := 0; i < 180; i++ {
		sb.WriteString("少年韩立在山林间默默行走，青石小路蜿蜒曲折，晨雾笼罩着远处的峭壁与松林。")
		sb.WriteString("他怀中揣着干粮，心中盘算着如何通过山门考核，眼神平静却透着远超同龄人的谨慎。\n")
	}
	// Inject a giant single-line unstructured paragraph with NO newlines + a distinct climax keyword!
	for i := 0; i < 120; i++ {
		sb.WriteString("夜色深沉如水，石屋内的药香愈发诡异，墙角的丹炉发出低沉嗡鸣。")
		if i == 60 {
			sb.WriteString("就在微弱月光映照下，草丛里露出一只布满暗金叶纹的掌天瓶，瓶口凝结着一滴翠绿欲滴的神秘绿液。")
		}
	}
	sb.WriteString("\n")
	for i := 0; i < 180; i++ {
		sb.WriteString("此后数月，他在后山僻静药园独自打坐吐纳，从不轻易显露行迹，一步步积蓄实力。\n")
	}
	unstructuredText := sb.String()

	// Import unstructured novel via POST /api/canvas/novel/books/import
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "无章回非结构化测试长篇",
		"text":        unstructuredText,
		"windowRunes": 8000,
	})
	if rrImp.Code != 200 {
		t.Fatalf("import unstructured book failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impOut struct {
		Book struct {
			ID            string `json:"id"`
			TotalRunes    int    `json:"totalRunes"`
			StructureKind string `json:"structureKind"`
			SegmentCount  int    `json:"segmentCount"`
		} `json:"book"`
		InitialSlice struct {
			Text          string `json:"text"`
			RuneCount     int    `json:"runeCount"`
			EndRune       int    `json:"endRune"`
			NextStartRune int    `json:"nextStartRune"`
		} `json:"initialSlice"`
	}
	if err := json.Unmarshal(rrImp.Body.Bytes(), &impOut); err != nil {
		t.Fatal(err)
	}
	if impOut.Book.StructureKind != "unstructured_blocks" || impOut.Book.SegmentCount < 8 {
		t.Fatalf("expected unstructured_blocks with >=8 segments, got %+v", impOut.Book)
	}
	if impOut.InitialSlice.RuneCount < 5000 || impOut.InitialSlice.RuneCount > 10000 {
		t.Fatalf("unexpected initial slice runeCount: %d", impOut.InitialSlice.RuneCount)
	}

	// 2. Full-text search for "掌天瓶" inside the giant unstructured paragraph!
	rrSearch := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/novel/books/"+impOut.Book.ID+"?q=掌天瓶", nil)
	if rrSearch.Code != 200 {
		t.Fatalf("search failed: %d %s", rrSearch.Code, rrSearch.Body.String())
	}
	var searchOut struct {
		SearchHits []NovelSearchHit `json:"searchHits"`
	}
	_ = json.Unmarshal(rrSearch.Body.Bytes(), &searchOut)
	if len(searchOut.SearchHits) != 1 || !strings.Contains(searchOut.SearchHits[0].Snippet, "掌天瓶") {
		t.Fatalf("expected 1 search hit for 掌天瓶, got %+v", searchOut.SearchHits)
	}

	// 3. Slice around the search hit ("around_rune") -> extracted text must contain "掌天瓶" cleanly!
	rrAround := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/"+impOut.Book.ID+"/slice", map[string]any{
		"mode":        "around_rune",
		"aroundRune":  searchOut.SearchHits[0].RuneOffset,
		"windowRunes": 6000,
	})
	if rrAround.Code != 200 {
		t.Fatalf("slice around_rune failed: %d %s", rrAround.Code, rrAround.Body.String())
	}
	var aroundOut struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(rrAround.Body.Bytes(), &aroundOut)
	if !strings.Contains(aroundOut.Text, "掌天瓶") {
		t.Fatalf("expected around_rune slice to contain 掌天瓶")
	}

	// 4. Incremental NovelBible merge: preserves existing locked refSpecs while appending new entities!
	existingBible := &NovelBible{
		Title: "凡人传",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "韩立", RoleTag: "男主", Appearance: "青布短衫山村清秀少年", RefSpecs: []generateItemRef{{Path: "/tmp/hanli_sheet.png"}}},
		},
	}
	nextBible := &NovelBible{
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "韩立", Appearance: "被覆盖测试"},
			{ID: "char_2", Name: "墨大夫", RoleTag: "反派", Appearance: "阴鸷老者灰袍山羊胡"},
		},
		Props: []NovelProp{
			{ID: "prop_1", Name: "掌天瓶", Description: "墨绿叶纹小瓶"},
		},
	}
	mergedBible := mergeIncrementalNovelBible(existingBible, nextBible)
	if len(mergedBible.Characters) != 2 || mergedBible.Characters[0].Appearance != "青布短衫山村清秀少年" || len(mergedBible.Characters[0].RefSpecs) != 1 {
		t.Fatalf("existing protagonist appearance/refSpecs should stay locked on incremental merge: %+v", mergedBible.Characters)
	}
	if mergedBible.Characters[1].Name != "墨大夫" || len(mergedBible.Props) != 1 || mergedBible.Props[0].Name != "掌天瓶" {
		t.Fatalf("expected new character 墨大夫 and prop 掌天瓶 appended: %+v", mergedBible)
	}

	// 5. Optional local benchmark smoke check when HANDRAW_BENCH_NOVEL_FILE is set.
	if realSample := strings.TrimSpace(os.Getenv("HANDRAW_BENCH_NOVEL_FILE")); realSample != "" {
		if rawReal, err := os.ReadFile(realSample); err == nil && len(rawReal) > 1000000 {
			t0 := time.Now()
			meta := IndexNovelContent("nbook_real", "", filepath.Base(realSample), strings.ReplaceAll(string(rawReal), "\r\n", "\n"))
			elapsed := time.Since(t0)
			if meta.TotalRunes < 1000000 || meta.SegmentCount < 100 {
				t.Fatalf("large novel index unexpected: totalRunes=%d segments=%d", meta.TotalRunes, meta.SegmentCount)
			}
			t.Logf("Indexed large novel (%d runes, %d segments, storyStartRune=%d) in %v",
				meta.TotalRunes, meta.SegmentCount, meta.StoryStartRune, elapsed)
		}
	}
}

func TestNovelBibleAsyncAssetSheetPreviewAndLiveStatus(t *testing.T) {
	pngBytes := tinyPNG(t)
	b64PNG := base64.StdEncoding.EncodeToString(pngBytes)

	releaseGen := make(chan struct{})
	genStarted := make(chan struct{})
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/images/generations"):
			select {
			case genStarted <- struct{}{}:
			default:
			}
			<-releaseGen
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"b64_json": b64PNG}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mockAPI.Close)
	t.Cleanup(func() {
		select {
		case <-releaseGen:
		default:
			close(releaseGen)
		}
	})

	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockbible",
			Name:    "MockBible",
			Kind:    "openai",
			Purpose: "image",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models: []settings.Model{
				{ID: "img-sheet", Label: "Img Sheet", Kind: "image"},
			},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mockbible", "sk-test")
	h := srv.Handler()

	// 1. previewOnly=true returns exact assembled spec without creating a run.
	rrPrev := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/asset-image", map[string]any{
		"kind":         "character",
		"id":           "char_1",
		"name":         "韩立",
		"roleTag":      "男主",
		"description":  "18岁山村清秀少年，身穿青布短衫",
		"worldSummary": "古风修仙山门云海",
		"style":        "FA-001",
		"previewOnly":  true,
	})
	if rrPrev.Code != 200 {
		t.Fatalf("previewOnly failed: %d %s", rrPrev.Code, rrPrev.Body.String())
	}
	var prevOut map[string]any
	_ = json.Unmarshal(rrPrev.Body.Bytes(), &prevOut)
	if prevOut["refRole"] != "角色长相" || !strings.Contains(asString(prevOut["theme"]), "韩立") || prevOut["suppressGraphicTextSuffix"] != true {
		t.Fatalf("unexpected previewOnly response: %+v", prevOut)
	}

	// 1b. /api/prompt for a Novel Bible casting sheet (suppressGraphicTextSuffix=true) omits poster copywriting suffix (#326).
	rrPrompt := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"style":                     prevOut["style"],
		"layout":                    prevOut["layout"],
		"theme":                     prevOut["theme"],
		"ratio":                     prevOut["ratio"],
		"mode":                      prevOut["mode"],
		"suppressGraphicTextSuffix": true,
	})
	if rrPrompt.Code != 200 {
		t.Fatalf("preview /api/prompt failed: %d %s", rrPrompt.Code, rrPrompt.Body.String())
	}
	promptBody := rrPrompt.Body.String()
	for _, forbidden := range []string{"如果主题直白包含画面元素", "文字参与构图", "画面隐喻", "图片必须有文字"} {
		if strings.Contains(promptBody, forbidden) {
			t.Fatalf("Novel Bible casting prompt must NOT include poster suffix %q, got: %s", forbidden, promptBody)
		}
	}

	// 2. wait=false returns immediately with runId + imageId while generation is in flight.
	rrSub := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/asset-image", map[string]any{
		"kind":        "prop",
		"id":          "prop_1",
		"name":        "掌天瓶",
		"description": "墨绿色叶片花纹古朴小瓶",
		"style":       "FA-001",
		"modelRef":    "mockbible:img-sheet",
		"wait":        false,
	})
	if rrSub.Code != 200 {
		t.Fatalf("async asset-image failed: %d %s", rrSub.Code, rrSub.Body.String())
	}
	var subOut struct {
		RunID    string `json:"runId"`
		ImageID  string `json:"imageId"`
		RefRole  string `json:"refRole"`
		ModelRef string `json:"modelRef"`
	}
	_ = json.Unmarshal(rrSub.Body.Bytes(), &subOut)
	if subOut.RunID == "" || subOut.ImageID == "" || subOut.RefRole != "服装道具" {
		t.Fatalf("unexpected async submit response: %+v", subOut)
	}

	// Wait until mock provider receives the in-flight request, then check live /asset-status -> running!
	select {
	case <-genStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for mock generation to start")
	}

	rrLive := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/asset-status", map[string]any{
		"runIds": []string{subOut.RunID},
	})
	if rrLive.Code != 200 {
		t.Fatalf("asset-status failed: %d %s", rrLive.Code, rrLive.Body.String())
	}
	var liveOut struct {
		Runs map[string]store.Run `json:"runs"`
	}
	_ = json.Unmarshal(rrLive.Body.Bytes(), &liveOut)
	runWhileActive := liveOut.Runs[subOut.RunID]
	if len(runWhileActive.Images) != 1 || (runWhileActive.Images[0].Status != "running" && runWhileActive.Images[0].Status != "queued") {
		t.Fatalf("expected live status queued/running while blocked, got %+v", runWhileActive.Images)
	}

	// Release mock generation and verify /asset-status transitions to done with local image path!
	close(releaseGen)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rrDone := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/asset-status", map[string]any{
			"runIds": []string{subOut.RunID},
		})
		_ = json.Unmarshal(rrDone.Body.Bytes(), &liveOut)
		rDone := liveOut.Runs[subOut.RunID]
		if len(rDone.Images) == 1 && rDone.Images[0].Status == "done" && rDone.Images[0].Path != "" {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for async asset sheet to reach done: %+v", liveOut.Runs[subOut.RunID])
}

func TestCanvasAutoTitleAndDocReopenDelete(t *testing.T) {
	failLLM := false
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			if failLLM {
				http.Error(w, "upstream down", http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": `{"title":"《凡人·掌天瓶推文》"}`}}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(mockAPI.Close)

	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()

	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mocktitle",
			Name:    "MockTitle",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "fast-txt", Label: "Fast", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mocktitle", "sk-test")
	h := srv.Handler()

	// 1. AI short naming returns sanitized short title without quotes/brackets.
	rrAI := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/auto-title", map[string]any{
		"kind":          "novel_promo",
		"currentName":   "小说推文工坊",
		"novelTitle":    "《凡人修仙传》人界篇",
		"sliceLabel":    "第1~3章",
		"characters":    []string{"韩立", "墨大夫"},
		"topics":        []string{"七玄门少年偶得神秘小绿瓶"},
		"existingNames": []string{"凡人修仙传·老画布"},
		"modelRef":      "mocktitle:fast-txt",
	})
	if rrAI.Code != 200 {
		t.Fatalf("auto-title failed: %d %s", rrAI.Code, rrAI.Body.String())
	}
	var aiOut struct {
		Title        string `json:"title"`
		Source       string `json:"source"`
		UsedFallback bool   `json:"usedFallback"`
	}
	_ = json.Unmarshal(rrAI.Body.Bytes(), &aiOut)
	if aiOut.Source != "ai" || aiOut.Title != "凡人·掌天瓶推文" {
		t.Fatalf("expected sanitized AI title 凡人·掌天瓶推文, got %+v", aiOut)
	}

	// 2. When AI fails/is unreachable, fall back cleanly to keeping the existing/old name (#319).
	failLLM = true
	rrFB := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/auto-title", map[string]any{
		"kind":        "novel_promo",
		"currentName": "小说推文工坊（旧名兜底）",
		"novelTitle":  "凡人修仙传",
		"modelRef":    "mocktitle:fast-txt",
	})
	if rrFB.Code != 200 {
		t.Fatalf("auto-title fallback failed: %d %s", rrFB.Code, rrFB.Body.String())
	}
	_ = json.Unmarshal(rrFB.Body.Bytes(), &aiOut)
	if aiOut.Source != "old_name" || !aiOut.UsedFallback || aiOut.Title != "小说推文工坊（旧名兜底）" {
		t.Fatalf("expected old_name fallback preserving currentName, got %+v", aiOut)
	}

	// 3. Auto-saved canvas can be created, listed, reopened, and deleted.
	rrPut := doReq(t, h, srv.Token, http.MethodPut, "/api/docs/canvas/new", map[string]any{
		"name": "凡人·掌天瓶推文",
		"data": map[string]any{"format": 2, "nodes": []any{}, "edges": []any{}, "executed": true, "aiNamed": true},
	})
	if rrPut.Code != 200 {
		t.Fatalf("save canvas failed: %d %s", rrPut.Code, rrPut.Body.String())
	}
	var putOut struct {
		Doc store.Doc `json:"doc"`
	}
	_ = json.Unmarshal(rrPut.Body.Bytes(), &putOut)
	if putOut.Doc.ID == "" || putOut.Doc.Name != "凡人·掌天瓶推文" {
		t.Fatalf("unexpected saved doc: %+v", putOut.Doc)
	}

	rrGet := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas/"+putOut.Doc.ID, nil)
	if rrGet.Code != 200 || !strings.Contains(rrGet.Body.String(), "凡人·掌天瓶推文") {
		t.Fatalf("reopen canvas failed: %d %s", rrGet.Code, rrGet.Body.String())
	}

	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/docs/canvas/"+putOut.Doc.ID, nil)
	if rrDel.Code != 200 {
		t.Fatalf("delete canvas failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas", nil)
	if strings.Contains(rrList.Body.String(), putOut.Doc.ID) {
		t.Fatalf("deleted canvas should no longer appear in list: %s", rrList.Body.String())
	}
}

func TestNovelAnalyzeAIRecommendedEpisodeAndImageCounts(t *testing.T) {
	var capturedPrompt string
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			var body struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, m := range body.Messages {
				capturedPrompt += m.Content + "\n"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": `{
							"pacingReason": "本段含入宗、得宝、首战 3 处强转折，推荐拆 3 集，高潮集配 9 张",
							"bible": {"title":"凡人传","genre":"古风修仙","characters":[{"id":"char_1","name":"韩立","roleTag":"男主","appearance":"清秀山村少年青布短衫"}]},
							"episodes": [
								{"topic":"第一集：山村少年踏入七玄门","angle":"反差起势","sourceExcerpt":"韩立离家拜师","cliffhanger":"墨大夫眼神诡异","imageCount":6},
								{"topic":"第二集：后山捡到神秘小绿瓶","angle":"金手指觉醒","sourceExcerpt":"小绿瓶催熟灵草","cliffhanger":"窗外脚步逼近","imageCount":7},
								{"topic":"第三集：暗室反杀惊天反转","angle":"智斗高潮","sourceExcerpt":"韩立识破夺舍阴谋","cliffhanger":"真正危机才刚开始","imageCount":9}
							]
						}`,
					},
				}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(mockAPI.Close)

	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()
	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockrec",
			Name:    "MockRec",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "txt-rec", Label: "Rec", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mockrec", "sk-test")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/analyze", map[string]any{
		"title":            "凡人传",
		"text":             strings.Repeat("韩立在七玄门后山发现墨绿色小瓶，连夜试药催熟千年灵草，识破墨大夫图谋。", 40),
		"splitMode":        "episodes",
		"episodeCount":     0,
		"episodeCountAuto": true,
		"imageCountAuto":   true,
		"modelRef":         "mockrec:txt-rec",
	})
	if rr.Code != 200 {
		t.Fatalf("analyze auto counts failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Episodes                []BatchTopicItem `json:"episodes"`
		RecommendedEpisodeCount int              `json:"recommendedEpisodeCount"`
		RecommendedImageCount   int              `json:"recommendedImageCount"`
		PacingReason            string           `json:"pacingReason"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if !strings.Contains(capturedPrompt, "AI 智能推荐集数") || !strings.Contains(capturedPrompt, "智能推荐张数") {
		t.Fatalf("expected AI recommendation prompts sent to LLM, got: %s", capturedPrompt)
	}
	if out.RecommendedEpisodeCount != 3 || len(out.Episodes) != 3 || out.Episodes[2].ImageCount != 9 || out.PacingReason == "" {
		t.Fatalf("unexpected AI-recommended analyze response: %+v", out)
	}
}

func TestNovelEpisodeStructureCoherenceFirst(t *testing.T) {
	// 1. Single chapter (~3,400 runes) preceded by a volume header ("第一卷 ...") MUST be treated as 1 chapter
	//    and prefer 1 cohesive episode rather than forcing a 2-episode split (#320).
	singleCh := "第一卷 山海初启\n\n第一章 青石小村\n\n" + strings.Repeat("清晨薄雾笼罩山村，少年背起竹篓踏上山路，听闻镇上宗门招收外门弟子，心中波澜起伏。", 85)
	g1 := analyzeNovelEpisodeStructure(singleCh, len([]rune(singleCh)))
	if g1.ChapterCount != 1 {
		t.Fatalf("expected 1 story chapter (excluding volume wrapper), got %d (%v)", g1.ChapterCount, g1.ChapterHeadings)
	}
	if g1.MinEpisodes != 1 || g1.PreferredHint != 1 || g1.MaxEpisodes != 2 {
		t.Fatalf("expected coherence-first bounds 1..2 (pref 1) for single chapter, got %+v", g1)
	}
	if !strings.Contains(g1.SplitAdvice, "1 集") {
		t.Fatalf("expected advice preferring 1 cohesive episode, got: %s", g1.SplitAdvice)
	}

	// 2. Multi-chapter slice with a short truncated trailing chapter stub (<700 runes) excludes the stub.
	body := strings.Repeat("山谷中灵雾翻涌，众人各怀心思，一场暗流涌动的试炼悄然拉开帷幕。", 90)
	multiStub := "第一章 入门风波\n" + body + "\n\n第二章 试炼开启\n" + body + "\n\n第三章 秘境惊变\n" + body + "\n\n第四章 暗影再现\n刚推开石门，四周便暗了下来。"
	g2 := analyzeNovelEpisodeStructure(multiStub, len([]rune(multiStub)))
	if g2.ChapterCount != 3 || !g2.HasTrailingStub {
		t.Fatalf("expected 3 full chapters + trailing stub ignored, got %+v", g2)
	}
	if g2.MaxEpisodes != 3 || !strings.Contains(g2.SplitAdvice, "残段") {
		t.Fatalf("unexpected multi-chapter stub guidance: %+v", g2)
	}

	// 3. Unstructured ~3,200-rune excerpt without headings prefers 1 cohesive episode.
	unstructured := "第一章的故事其实早就埋下了伏笔，只是当时村里谁也没料到后来的那场大雨会彻底改变每个人的命运走向和前途。\n" + strings.Repeat("雨夜里灯火摇曳，屋内几人沉默对坐，窗外雷声滚滚。", 120)
	g3 := analyzeNovelEpisodeStructure(unstructured, len([]rune(unstructured)))
	if g3.ChapterCount != 0 {
		t.Fatalf("long prose sentence should not be counted as chapter heading, got %+v", g3)
	}
	if g3.MinEpisodes != 1 || g3.PreferredHint != 1 {
		t.Fatalf("expected unstructured medium text to prefer 1 episode, got %+v", g3)
	}
}

func TestNovelFirstPersonPOVKinshipRulesGeneralizable(t *testing.T) {
	// 1. Single-character surname protagonist + relatives + unrelated surnames.
	bible1 := NormalizeNovelBible(&NovelBible{
		Title:        "青云纪事",
		Genre:        "古风仙侠",
		NarrativePOV: "first_person",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "林凡", RoleTag: "男主", Appearance: "青布短衫少年"},
			{ID: "char_2", Name: "林父", RoleTag: "配角", Appearance: "朴素中年农夫"},
			{ID: "char_3", Name: "林母", RoleTag: "主角之母", Appearance: "温婉妇人"},
			{ID: "char_4", Name: "林三叔", RoleTag: "配角", Appearance: "精明商贩"},
			{ID: "char_5", Name: "陈大夫", RoleTag: "师父", Appearance: "白须老者"},
			{ID: "char_6", Name: "张师兄", RoleTag: "配角", Appearance: "青袍青年"},
		},
	})
	if got := detectNovelPOVProtagonist(bible1); got != "林凡" {
		t.Fatalf("expected protagonist 林凡, got %q", got)
	}
	rels1 := strings.Join(detectNovelProtagonistRelatives(bible1, "林凡"), ",")
	for _, want := range []string{"林父", "林母", "林三叔"} {
		if !strings.Contains(rels1, want) {
			t.Fatalf("expected relative %q flagged, got %q", want, rels1)
		}
	}
	for _, avoid := range []string{"陈大夫", "张师兄"} {
		if strings.Contains(rels1, avoid) {
			t.Fatalf("unrelated character %q should not be flagged as protagonist relative: %q", avoid, rels1)
		}
	}

	// 2. Compound surname protagonist ("欧阳明") + relative roleTag.
	bible2 := NormalizeNovelBible(&NovelBible{
		Title:        "长歌行",
		Genre:        "武侠江湖",
		NarrativePOV: "first_person",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "欧阳明", RoleTag: "主角", Appearance: "玄衣少侠"},
			{ID: "char_2", Name: "欧阳父", RoleTag: "配角", Appearance: "威严家主"},
			{ID: "char_3", Name: "小昭", RoleTag: "主角之妹", Appearance: "双髻少女"},
			{ID: "char_4", Name: "李长老", RoleTag: "反派", Appearance: "黑袍老者"},
		},
	})
	if sn := extractChineseSurname("欧阳明"); sn != "欧阳" {
		t.Fatalf("expected compound surname 欧阳, got %q", sn)
	}
	rels2 := strings.Join(detectNovelProtagonistRelatives(bible2, "欧阳明"), ",")
	if !strings.Contains(rels2, "欧阳父") || !strings.Contains(rels2, "小昭") || strings.Contains(rels2, "李长老") {
		t.Fatalf("unexpected compound-surname relative detection: %q", rels2)
	}

	// 3. Shared POV guide includes both general linguistic rules and dynamic anchor.
	guide := novelPOVPromptGuide("first_person", bible1, "storyboard")
	for _, must := range []string{"第一人称（「我」）沉浸改写与称谓铁律", "亲属与家族称谓自然转化", "区分本家与外姓", "林凡", "林父"} {
		if !strings.Contains(guide, must) {
			t.Fatalf("POV guide missing %q:\n%s", must, guide)
		}
	}

	// 4. Image anchor block carries first-person guard only for first_person POV.
	_, anchorFP := assembleNovelSlideRefsAndAnchors(bible1, BatchSlidePlan{CharacterIDs: []string{"char_1", "char_2"}}, 1, IPRefModeNone)
	if !strings.Contains(anchorFP, "画面文字视角提醒") {
		t.Fatalf("expected first-person on-image text guard in anchor: %s", anchorFP)
	}
	bibleTP := *bible1
	bibleTP.NarrativePOV = "third_person"
	_, anchorTP := assembleNovelSlideRefsAndAnchors(&bibleTP, BatchSlidePlan{CharacterIDs: []string{"char_1", "char_2"}}, 1, IPRefModeNone)
	if strings.Contains(anchorTP, "画面文字视角提醒") {
		t.Fatalf("third_person anchor should not include first-person guard: %s", anchorTP)
	}
}

func TestNovelDramaticCraftAdaptStyleAndHookPayoffFlow(t *testing.T) {
	if NormalizeNovelAdaptStyle("") != "viral_hook" || NormalizeNovelAdaptStyle("faithful_immersive") != "faithful_immersive" {
		t.Fatalf("unexpected NormalizeNovelAdaptStyle behavior")
	}
	var capturedPrompts []string
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			var body struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			var joined strings.Builder
			for _, m := range body.Messages {
				joined.WriteString(m.Content + "\n")
			}
			capturedPrompts = append(capturedPrompts, joined.String())
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": `{
							"storyCore": "山村少年为了替家里挣一口活命粮踏入宗门试炼，却在众人以为他资质最差时独自握住决定生死的关键信物。",
							"pacingReason": "原文为完整单章，保持 1 集连贯叙事并配 8 张分镜承载细节",
							"bible": {"title":"青石村少年","genre":"古风修仙","characters":[{"id":"char_1","name":"陈舟","roleTag":"男主","appearance":"清瘦山村少年布衣草鞋"}]},
							"episodes": [
								{
									"topic": "全村都笑我资质垫底，却不知我袖里藏着能改写试炼名次的旧玉牌",
									"openingHook": "试炼石碑毫无亮光，管事当众把我的木牌划掉，而我却听见石碑底座传来一声只有我能听见的轻响",
									"angle": "众人误判我是废材，唯独读者先看到玉牌暗纹发烫的信息差",
									"sourceExcerpt": "因为三叔塞来的举荐名额只剩最后一个，所以我硬着头皮上了试炼台；但是测灵碑毫无反应，管事当场把木牌扔回我脚边嗤笑「赶紧滚回山里种地」；所以我弯腰捡牌时顺手摸到袖中旧玉牌滚烫发亮，反手将半截碎牌按进碑底缺口，青光骤起震得管事倒退两步。",
									"payoff": "石碑青光大作惊呆全场，管事被迫当众拾回木牌把我名字补进内门候补榜",
									"cliffhanger": "散场后我刚回到偏房，却发现枕边多了一张写着「半夜子时，拿着碑底那半块玉来后山」的陌生字条",
									"suspense": "那枚旧玉牌究竟是母亲早年留下的信物，还是宗门失踪长老的遗物",
									"imageCount": 8
								}
							]
						}`,
					},
				}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(mockAPI.Close)

	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()
	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockcraft",
			Name:    "MockCraft",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "txt-craft", Label: "Craft", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mockcraft", "sk-test")
	h := srv.Handler()

	// 1. Default viral_hook analyze returns storyCore + openingHook + payoff + suspense and injects 6-hook + anti-cliché craft rules.
	rrViral := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/analyze", map[string]any{
		"title":            "青石村少年",
		"text":             "第一章 试炼风波\n\n" + strings.Repeat("试炼台前人头攒动，少年攥着木牌走上青石阶，石碑微光闪烁间暗藏玄机。", 60),
		"splitMode":        "episodes",
		"episodeCountAuto": true,
		"imageCountAuto":   true,
		"narrativePov":     "first_person",
		"adaptStyle":       "viral_hook",
		"modelRef":         "mockcraft:txt-craft",
	})
	if rrViral.Code != 200 {
		t.Fatalf("viral_hook analyze failed: %d %s", rrViral.Code, rrViral.Body.String())
	}
	var out struct {
		StoryCore  string           `json:"storyCore"`
		AdaptStyle string           `json:"adaptStyle"`
		Episodes   []BatchTopicItem `json:"episodes"`
	}
	_ = json.Unmarshal(rrViral.Body.Bytes(), &out)
	if out.AdaptStyle != "viral_hook" || out.StoryCore == "" || len(out.Episodes) != 1 {
		t.Fatalf("unexpected viral_hook analyze response: %+v", out)
	}
	ep := out.Episodes[0]
	if ep.OpeningHook == "" || ep.Payoff == "" || ep.Cliffhanger == "" || ep.Suspense == "" {
		t.Fatalf("expected structured openingHook/payoff/cliffhanger/suspense, got %+v", ep)
	}
	for _, must := range []string{"故事核与信息差", "叙事道具黄金判据", "先喂肉再留钩", "反模板黑名单", "行动钩", "穿帮钩"} {
		if !strings.Contains(capturedPrompts[0], must) {
			t.Fatalf("viral_hook prompt missing %q", must)
		}
	}

	// 2. faithful_immersive style switches prompt craft cleanly without forcing melodrama.
	rrFaith := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/analyze", map[string]any{
		"title":            "青石村少年",
		"text":             "第一章 试炼风波\n\n" + strings.Repeat("晨雾笼罩山村，少年背起行囊告别双亲踏上远行之路。", 55),
		"splitMode":        "single",
		"narrativePov":     "first_person",
		"adaptStyle":       "faithful_immersive",
		"modelRef":         "mockcraft:txt-craft",
	})
	if rrFaith.Code != 200 {
		t.Fatalf("faithful_immersive analyze failed: %d %s", rrFaith.Code, rrFaith.Body.String())
	}
	if len(capturedPrompts) < 2 || !strings.Contains(capturedPrompts[1], "忠实原著沉浸流") {
		t.Fatalf("expected faithful_immersive style injected in prompt")
	}

	// 3. NovelBible owns canonical art style: preserved through normalization, incremental merge, and batch resolution (#325).
	nb1 := NormalizeNovelBible(&NovelBible{Title: "青石村少年", Style: "  FA-019  "})
	if nb1.Style != "FA-019" {
		t.Fatalf("expected trimmed NovelBible.Style FA-019, got %q", nb1.Style)
	}
	merged := mergeIncrementalNovelBible(nb1, &NovelBible{Title: "青石村少年", Style: "FA-099"})
	if merged.Style != "FA-019" {
		t.Fatalf("incremental merge should preserve locked NovelBible.Style FA-019, got %q", merged.Style)
	}
	runner := newXHSBatchRunner(srv)
	batchDoc := &XHSBatchDoc{
		WorkflowKind:  WorkflowKindNovelPromo,
		StyleStrategy: StyleStrategySingle,
		NovelBible:    nb1,
		VisualConfig:  BatchVisualConfig{Style1: "FA-002"},
		Items:         []BatchTopicItem{{ID: "tp_1", Topic: "测试分集", Enabled: true}},
	}
	gotStyle, _, _ := runner.resolveDeterministicStyle(context.Background(), batchDoc, 0)
	if gotStyle != "FA-019" {
		t.Fatalf("expected NovelBible.Style FA-019 to override fallback VisualConfig.Style1, got %q", gotStyle)
	}
}

func TestNovelHybridPromoImmersionAndThemeSanitizer(t *testing.T) {
	valid := map[string]bool{
		"SC-001": true, "SC-005": true, "SC-014": true,
		"SB-002": true, "SB-003": true, "SB-006": true,
		"IP-008": true, "IG-002": true, "IG-004": true,
	}

	// 1. Default hybrid_promo strictly rejects knowledge-explainer layouts (IP-008 / IG-*).
	for _, badLay := range []string{"IP-008", "IG-002", "IG-004"} {
		got := resolveSafeNovelLayout(badLay, "world_map", FormatStrategyHybridPromo, "SB-002", 1, 9, valid)
		if isExplainerNovelLayout(got) {
			t.Fatalf("hybrid_promo must NOT allow explainer layout %s, got %s", badLay, got)
		}
	}
	// Default visualKind fallback for slide 2 of a 9-slide hybrid_promo stays comic/story (no IP-008).
	if def2 := defaultLayoutForNovelVisualKind("", FormatStrategyHybridPromo, "", 1, 9); isExplainerNovelLayout(def2) {
		t.Fatalf("hybrid_promo slide 2 default must be story/comic, got %s", def2)
	}

	// 2. Explicit infographic_decode still allows IP-008 and IG-004 for mystery/rules decoding.
	if got := resolveSafeNovelLayout("IP-008", "world_map", FormatStrategyInfographicDecode, "SB-002", 1, 9, valid); got != "IP-008" {
		t.Fatalf("infographic_decode should keep IP-008, got %s", got)
	}
	if got := resolveSafeNovelLayout("IG-004", "clue_infographic", FormatStrategyInfographicDecode, "SB-002", 4, 9, valid); got != "IG-004" {
		t.Fatalf("infographic_decode should keep IG-004, got %s", got)
	}

	// 3. sanitizeNovelSlideTheme strips layout meta prefixes and bare Chinese panel list markers (#327).
	s1 := sanitizeNovelSlideTheme("四格起承转合：一、我把半人高的柴捆靠在柴垛上；二、我垂着手给三叔见礼；四、他转头冲我爹说免费习武。")
	if strings.Contains(s1, "四格起承转合") || strings.Contains(s1, "一、") || strings.Contains(s1, "二、") || strings.Contains(s1, "四、") {
		t.Fatalf("expected meta prefix and panel numbers stripped, got: %q", s1)
	}
	if !strings.Contains(s1, "我把半人高的柴捆靠在柴垛上") || !strings.Contains(s1, "我垂着手给三叔见礼") {
		t.Fatalf("normal prose should be preserved, got: %q", s1)
	}
	s2 := sanitizeNovelSlideTheme("线索对比信息图：白布包摊在旧木桌上，几块碎银滚出来。")
	if strings.HasPrefix(s2, "线索对比") || !strings.HasPrefix(s2, "白布包摊在旧木桌上") {
		t.Fatalf("expected infographic meta prefix stripped, got: %q", s2)
	}
}

func TestNovelSerializedContinuationPreviousContextAndBibleGrowth(t *testing.T) {
	// 1. Expanded incremental Bible merge supports >12 characters across serialized chapters while preserving Style & RefSpecs (#328).
	var ch1Chars []NovelCharacter
	for i := 1; i <= 10; i++ {
		ch1Chars = append(ch1Chars, NovelCharacter{
			ID:         fmt.Sprintf("char_%d", i),
			Name:       fmt.Sprintf("前章角色%d", i),
			Appearance: "旧章锚点",
			RefSpecs:   []generateItemRef{{Path: fmt.Sprintf("/tmp/c%d.png", i)}},
		})
	}
	var ch2Chars []NovelCharacter
	for i := 11; i <= 16; i++ {
		ch2Chars = append(ch2Chars, NovelCharacter{
			ID:         fmt.Sprintf("char_%d", i),
			Name:       fmt.Sprintf("续章新角色%d", i),
			Appearance: "新章锚点",
		})
	}
	merged := mergeIncrementalNovelBible(
		&NovelBible{Title: "连载长篇", Style: "FA-019", Characters: ch1Chars},
		&NovelBible{Title: "连载长篇", Style: "FA-002", Characters: ch2Chars},
	)
	if len(merged.Characters) != 16 || merged.Style != "FA-019" || len(merged.Characters[0].RefSpecs) != 1 {
		t.Fatalf("expected 16 merged characters preserving style FA-019 and refSpecs, got len=%d style=%q", len(merged.Characters), merged.Style)
	}

	// 2. mergeBatchItems keeps Chapter 1 completed ("done") episodes intact when Chapter 2 pending episodes are appended.
	existing := []BatchTopicItem{
		{ID: "ep_ch1", Index: 0, Topic: "第一章：告别山村", SourceLabel: "第一章", Status: "done", RunID: "run_ch1", PostID: "post_ch1", Enabled: true, ImageCount: 9},
	}
	incoming := []BatchTopicItem{
		{ID: "ep_ch1", Index: 0, Topic: "第一章：告别山村", SourceLabel: "第一章", Enabled: true, ImageCount: 9},
		{ID: "ep_ch2", Index: 1, Topic: "第二章：七玄门入门试炼", SourceLabel: "第二章", Enabled: true, ImageCount: 8},
	}
	mergedItems := MergeBatchTopicItems(existing, incoming, 7)
	if len(mergedItems) != 2 {
		t.Fatalf("expected 2 merged episodes, got %d", len(mergedItems))
	}
	if mergedItems[0].Status != "done" || mergedItems[0].RunID != "run_ch1" || mergedItems[0].PostID != "post_ch1" {
		t.Fatalf("Chapter 1 completed episode must remain untouched: %+v", mergedItems[0])
	}
	if mergedItems[1].SourceLabel != "第二章" || mergedItems[1].Status != "pending" {
		t.Fatalf("Chapter 2 appended episode unexpected: %+v", mergedItems[1])
	}

	// 3. /api/canvas/novel/analyze injects previousContext and merges existingBible cleanly.
	var capturedUser string
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			var body struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, m := range body.Messages {
				if m.Role == "user" {
					capturedUser += m.Content + "\n"
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": `{
							"storyCore": "少年抵达七玄门山脚，必须在限时登山试炼中撑过体能极限才能留下。",
							"pacingReason": "第二章完整单章，保留 1 集",
							"bible": {"title":"青石村少年","genre":"古风修仙","characters":[{"id":"char_1","name":"墨大夫","roleTag":"师父","appearance":"瘦削阴郁老者黑布长袍"}]},
							"episodes": [{"topic":"马车刚停七玄门山脚，我才知道这场入门考验要命","openingHook":"木门推开，几十个孩子被赶上陡峭山道","sourceExcerpt":"承接上章马车抵达山门，管事立下规矩……","payoff":"撑到山顶被墨大夫挑中","cliffhanger":"墨大夫盯着我的脉象微微一笑","imageCount":8}]
						}`,
					},
				}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(mockAPI.Close)

	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()
	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockser",
			Name:    "MockSer",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "txt-ser", Label: "Ser", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mockser", "sk-test")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/analyze", map[string]any{
		"title":            "青石村少年",
		"text":             "第二章 七玄门试炼\n\n" + strings.Repeat("马车停在七玄门青石阶前，数十名少年列队迎接入门考验，墨大夫在一旁默默打量。", 45),
		"splitMode":        "episodes",
		"episodeCountAuto": true,
		"incrementalBible": true,
		"previousContext":  "上一集标题：《告别山村》；上一集结尾悬念：马车驶向七玄门山门。",
		"existingBible": map[string]any{
			"title": "青石村少年",
			"style": "FA-019",
			"characters": []map[string]any{
				{"id": "char_1", "name": "陈舟", "roleTag": "男主", "appearance": "黑瘦山村少年", "refSpecs": []map[string]any{{"path": "/tmp/chenzhou.png"}}},
				{"id": "char_2", "name": "陈母", "roleTag": "主角之母", "appearance": "朴素农妇", "refSpecs": []map[string]any{{"path": "/tmp/chenmu.png"}}},
			},
		},
		"modelRef": "mockser:txt-ser",
	})
	if rr.Code != 200 {
		t.Fatalf("serialized chapter 2 analyze failed: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(capturedUser, "前情承接") || !strings.Contains(capturedUser, "告别山村") {
		t.Fatalf("expected previousContext injected into user prompt, got: %s", capturedUser)
	}
	var out struct {
		Bible NovelBible `json:"bible"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if len(out.Bible.Characters) != 3 || out.Bible.Style != "FA-019" {
		t.Fatalf("expected 3 merged characters (陈舟+陈母+墨大夫) preserving style FA-019, got %+v", out.Bible)
	}
}

func TestNovelProjectLifecycleAndChapterVaultScoping(t *testing.T) {
	var capturedAnalyzeUser string
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			var body struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, m := range body.Messages {
				if m.Role == "user" {
					capturedAnalyzeUser += m.Content + "\n"
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": `{
							"storyCore": "入门四年后，十四岁的韩立在神手谷药园暗中催熟灵药，同时提防墨大夫的试探。",
							"pacingReason": "单章完整剧情，保留 1 集",
							"bible": {
								"title": "凡人修仙传",
								"genre": "古风仙侠",
								"eraSpec": "架空五代北宋乡野与江湖门派：粗麻短褐、青布弟子服与竹木药庐",
								"characters": [
									{
										"id": "char_1",
										"name": "二愣子",
										"roleTag": "男主",
										"scope": "core",
										"baseFeatures": "皮肤微黑、眉眼沉稳内敛的普通少年骨相",
										"appearance": "14岁清瘦少年，身着七玄门内门青布长衫，腰系药囊",
										"looks": [{"id":"look_new","label":"十四岁七玄门青衫","periodTag":"七玄门学医期","appearance":"14岁清瘦少年，身着七玄门内门青布长衫，腰系药囊"}]
									},
									{
										"id": "char_new",
										"name": "墨大夫",
										"roleTag": "师父",
										"scope": "arc",
										"appearance": "五十余岁瘦高灰袍老者，留山羊胡，眼神阴鸷"
									}
								],
								"scenes": [
									{
										"id": "scene_new",
										"name": "神手谷药庐",
										"scope": "core",
										"description": "群山环抱的幽静竹木药庐，晾晒草药竹匾与青石药臼错落"
									}
								]
							},
							"episodes": [
								{
									"topic": "拜入神手谷第四年，师父看我的眼神越来越像在看一味药引",
									"openingHook": "夜半推窗，药庐外竹影里站着一动不动的灰袍身影",
									"sourceExcerpt": "我借口晾晒黄精避开墨大夫盘问，暗中核对无名口诀层数……",
									"payoff": "口诀突破第三层稳住暗伤",
									"cliffhanger": "墨大夫突然留下字条命我今夜子时独自进内堂",
									"imageCount": 8
								}
							]
						}`,
					},
				}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(mockAPI.Close)

	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()
	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockproj",
			Name:    "MockProj",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "txt-p", Label: "TxtP", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mockproj", "sk-test")
	h := srv.Handler()

	// 1. Create NovelProject with Chapter 1 (including core protagonist 韩立 alias 二愣子, arc 三叔, and ephemeral 村口土路).
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects", map[string]any{
		"title":   "凡人修仙传",
		"genre":   "古风仙侠",
		"eraSpec": "架空五代北宋乡野与江湖门派：粗麻短褐、夯土农舍与青砖酒楼",
		"style":   "FA-019",
		"vault": map[string]any{
			"title": "凡人修仙传",
			"style": "FA-019",
			"characters": []map[string]any{
				{
					"id":           "char_1",
					"name":         "韩立",
					"aliases":      []string{"二愣子"},
					"roleTag":      "男主",
					"scope":        "core",
					"baseFeatures": "皮肤微黑、眉眼沉稳内敛的普通少年骨相",
					"looks": []map[string]any{
						{
							"id":         "look_1",
							"label":      "十岁山村粗布装",
							"periodTag":  "十岁山村期",
							"appearance": "10岁黑瘦山村孩童，穿补丁粗麻短褐背柴篓",
							"refSpecs":   []map[string]any{{"path": "/tmp/hanli_10.png", "role": "角色长相", "label": "韩立"}},
						},
					},
				},
				{
					"id":         "char_2",
					"name":       "三叔",
					"roleTag":    "配角",
					"scope":      "arc",
					"appearance": "圆脸留小胡子的酒楼大掌柜，穿崭新绸缎长衫",
				},
			},
			"scenes": []map[string]any{
				{
					"id":          "scene_1",
					"name":        "村口土路",
					"scope":       "ephemeral",
					"description": "黄土夯实的山村小路与低矮土墙茅屋",
					"refSpecs":    []map[string]any{{"path": "/tmp/village_road.png", "role": "场景氛围", "label": "村口土路"}},
				},
			},
		},
		"chapters": []map[string]any{
			{
				"id":             "ch_1",
				"seq":            1,
				"title":          "第一章 山边小村",
				"canvasId":       "canvas_ch1",
				"episodeCount":   1,
				"status":         "done",
				"handoffSummary": "上一集结尾悬念：韩立随三叔乘马车离开山村前往七玄门。",
			},
		},
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create novel project failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var createOut struct {
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &createOut)
	projID := createOut.Project.ID
	if projID == "" || len(createOut.Project.Chapters) != 1 {
		t.Fatalf("unexpected created project: %+v", createOut.Project)
	}

	// 2. Analyze Chapter 2 bound to projectId:
	//    - Vault roster + Chapter 1 handoffSummary should be auto-injected.
	//    - Returned active chapter Bible must contain ONLY appearing entities (韩立 + 墨大夫 + 神手谷药庐), NOT 村口土路 or 三叔 (#330)!
	//    - 韩立 must match via alias "二愣子" and now hold 2 period Looks (look_1 keeping /tmp/hanli_10.png + look_2 active for Chapter 2) (#331)!
	rrCh2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/analyze", map[string]any{
		"projectId":        projID,
		"text":             "第二章 神手谷\n\n" + strings.Repeat("二愣子入神手谷已满四年，穿上了七玄门内门青布衫，每日在药庐跟着墨大夫识药炼功。", 38),
		"splitMode":        "episodes",
		"episodeCountAuto": true,
		"modelRef":         "mockproj:txt-p",
	})
	if rrCh2.Code != 200 {
		t.Fatalf("chapter 2 analyze with projectId failed: %d %s", rrCh2.Code, rrCh2.Body.String())
	}
	if !strings.Contains(capturedAnalyzeUser, "全书资产总库名录") || !strings.Contains(capturedAnalyzeUser, "离开山村前往七玄门") {
		t.Fatalf("expected compact vault roster and auto handoffSummary in prompt, got: %s", capturedAnalyzeUser)
	}

	var ch2Out struct {
		Bible   NovelBible   `json:"bible"`
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rrCh2.Body.Bytes(), &ch2Out)

	// Verify active chapter 2 Bible is lean (no 村口土路, no 三叔!).
	if len(ch2Out.Bible.Scenes) != 1 || ch2Out.Bible.Scenes[0].Name != "神手谷药庐" {
		t.Fatalf("ephemeral scene 村口土路 must NOT bloat Chapter 2 active Bible, got scenes: %+v", ch2Out.Bible.Scenes)
	}
	if len(ch2Out.Bible.Characters) != 2 || ch2Out.Bible.Characters[0].Name != "韩立" || ch2Out.Bible.Characters[1].Name != "墨大夫" {
		t.Fatalf("expected active Chapter 2 characters [韩立, 墨大夫], got: %+v", ch2Out.Bible.Characters)
	}
	hanLi := ch2Out.Bible.Characters[0]
	if len(hanLi.Looks) != 2 || hanLi.ActiveLookID != "look_2" || len(hanLi.Looks[0].RefSpecs) != 1 {
		t.Fatalf("expected 韩立 to have 2 looks with look_1 refSpec preserved and look_2 active, got: %+v", hanLi)
	}

	// Verify full Project Vault still retains 100% of historical assets & refSpecs (韩立 + 三叔 + 墨大夫, 村口土路 + 神手谷药庐)!
	if len(ch2Out.Project.Vault.Characters) != 3 || len(ch2Out.Project.Vault.Scenes) != 2 {
		t.Fatalf("expected full Project Vault to preserve all 3 chars and 2 scenes, got chars=%d scenes=%d",
			len(ch2Out.Project.Vault.Characters), len(ch2Out.Project.Vault.Scenes))
	}
	if len(ch2Out.Project.Vault.Scenes[0].RefSpecs) != 1 || ch2Out.Project.Vault.Scenes[0].RefSpecs[0].Path != "/tmp/village_road.png" {
		t.Fatalf("expected archived scene 村口土路 to keep its refSpec in Vault: %+v", ch2Out.Project.Vault.Scenes[0])
	}

	// 3. Sync Chapter 2 canvas into project ledger -> 2 ordered chapters ready for instant switching.
	rrSync := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+projID+"/sync-chapter", map[string]any{
		"chapter": map[string]any{
			"id":           "ch_2",
			"seq":          2,
			"title":        "第二章 神手谷",
			"canvasId":     "canvas_ch2",
			"episodeCount": 1,
			"status":       "analyzed",
		},
		"chapterBible": ch2Out.Bible,
	})
	if rrSync.Code != 200 {
		t.Fatalf("sync chapter 2 failed: %d %s", rrSync.Code, rrSync.Body.String())
	}
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/novel/projects", nil)
	if rrList.Code != 200 || !strings.Contains(rrList.Body.String(), "canvas_ch1") || !strings.Contains(rrList.Body.String(), "canvas_ch2") {
		t.Fatalf("expected project list to expose both chapter canvases: %d %s", rrList.Code, rrList.Body.String())
	}
}

func TestNovelCharacterMultiLooksAndSlideLookBinding(t *testing.T) {
	// 1. Legacy flat character normalizes losslessly into Looks[0] (#331).
	legacyBible := NormalizeNovelBible(&NovelBible{
		Title:   "测试书",
		EraSpec: "架空北宋江湖：粗麻与青衫",
		Characters: []NovelCharacter{
			{
				ID:         "char_1",
				Name:       "韩立",
				Aliases:    []string{"二愣子"},
				RoleTag:    "男主",
				Appearance: "10岁山村黑瘦少年，穿粗麻补丁短衣",
				RefSpecs:   []generateItemRef{{Path: "/tmp/look1.png", Role: "角色长相", Label: "韩立"}},
			},
		},
	})
	if len(legacyBible.Characters[0].Looks) != 1 || legacyBible.Characters[0].Looks[0].ID != "look_1" {
		t.Fatalf("expected legacy character to synthesize look_1, got %+v", legacyBible.Characters[0])
	}

	// 2. Add look_2 (with its own sheet) and look_3 (not yet rendered -> should fall back to look_1 face ref!).
	multiBible := NormalizeNovelBible(&NovelBible{
		Title:   "测试书",
		EraSpec: "架空北宋江湖：粗麻与青衫",
		Characters: []NovelCharacter{
			{
				ID:           "char_1",
				Name:         "韩立",
				Aliases:      []string{"二愣子"},
				RoleTag:      "男主",
				BaseFeatures: "眉眼沉稳内敛的黑瘦少年骨相",
				ActiveLookID: "look_1",
				Looks: []NovelCharacterLook{
					{
						ID:         "look_1",
						Label:      "十岁粗布装",
						Appearance: "10岁穿粗麻补丁短衣",
						RefSpecs:   []generateItemRef{{Path: "/tmp/look1.png", Role: "角色长相"}},
					},
					{
						ID:          "look_2",
						Label:       "夜行黑斗篷",
						Appearance:  "披玄黑夜行连帽斗篷遮掩身形",
						LockBaseRef: true,
						RefSpecs:    []generateItemRef{{Path: "/tmp/look2_night.png", Role: "角色长相"}},
					},
					{
						ID:          "look_3",
						Label:       "十四岁七玄门青衫",
						Appearance:  "14岁身着七玄门青布长衫",
						LockBaseRef: true,
						RefSpecs:    nil, // No dedicated sheet yet -> fallback to look_1 face ref
					},
				},
			},
		},
		Scenes: []NovelScene{
			{
				ID:          "scene_1",
				Name:        "神手谷药庐",
				Description: "白日阳光通透的竹木药庐",
				RefSpecs:    []generateItemRef{{Path: "/tmp/scene_day.png", Role: "场景氛围"}},
				Variants: []NovelSceneVariant{
					{
						ID:          "var_night",
						Label:       "暴雨夜战态",
						Description: "暴雨倾盆电闪雷鸣下的残破药庐",
						RefSpecs:    []generateItemRef{{Path: "/tmp/scene_storm.png", Role: "场景氛围"}},
					},
				},
			},
		},
	})

	// Slide A: default active look_1 + base scene
	refsA, anchorA := assembleNovelSlideRefsAndAnchors(multiBible, BatchSlidePlan{
		CharacterIDs: []string{"char_1"},
		SceneID:      "scene_1",
	}, 0, IPRefModeAll)
	if len(refsA) != 2 || refsA[0].Path != "/tmp/look1.png" || refsA[1].Path != "/tmp/scene_day.png" || !strings.Contains(anchorA, "架空北宋江湖") {
		t.Fatalf("Slide A default look/scene mismatch: refs=%+v anchor=%s", refsA, anchorA)
	}

	// Slide B: per-slide CharacterLooks override -> look_2 + SceneVariantID -> var_night
	refsB, anchorB := assembleNovelSlideRefsAndAnchors(multiBible, BatchSlidePlan{
		CharacterIDs:   []string{"char_1"},
		CharacterLooks: map[string]string{"char_1": "look_2"},
		SceneID:        "scene_1",
		SceneVariantID: "var_night",
	}, 1, IPRefModeAll)
	if len(refsB) != 2 || refsB[0].Path != "/tmp/look2_night.png" || refsB[1].Path != "/tmp/scene_storm.png" {
		t.Fatalf("Slide B look_2/var_night ref override mismatch: %+v", refsB)
	}
	if !strings.Contains(anchorB, "夜行黑斗篷") || !strings.Contains(anchorB, "暴雨夜战态") {
		t.Fatalf("Slide B anchor text should reflect look_2 and var_night, got: %s", anchorB)
	}

	// Slide C: inline char_1:look_3 syntax -> uses look_3 outfit text while falling back to look_1 face ref!
	refsC, anchorC := assembleNovelSlideRefsAndAnchors(multiBible, BatchSlidePlan{
		CharacterIDs: []string{"char_1:look_3"},
	}, 2, IPRefModeAll)
	if len(refsC) != 1 || refsC[0].Path != "/tmp/look1.png" || !strings.Contains(anchorC, "十四岁七玄门青衫") {
		t.Fatalf("Slide C unrendered look_3 should inject look_3 text + fallback look_1 face ref, got refs=%+v anchor=%s", refsC, anchorC)
	}

	// 3. /api/canvas/novel/asset-image previewOnly with lockBaseRef + baseRefPath + eraSpec + baseFeatures.
	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()
	rrPrev := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/asset-image", map[string]any{
		"kind":         "character",
		"id":           "char_1",
		"name":         "韩立",
		"roleTag":      "男主",
		"baseFeatures": "皮肤微黑、眉眼沉稳内敛的普通少年骨相",
		"lookId":       "look_2",
		"lookLabel":    "十四岁七玄门青衫",
		"baseRefPath":  "/tmp/look1.png",
		"lockBaseRef":  true,
		"eraSpec":      "架空北宋江湖门派",
		"description":  "14岁清瘦少年，身着七玄门青布长衫",
		"style":        "FA-019",
		"previewOnly":  true,
	})
	if rrPrev.Code != 200 {
		t.Fatalf("face-locked asset preview failed: %d %s", rrPrev.Code, rrPrev.Body.String())
	}
	var prev map[string]any
	_ = json.Unmarshal(rrPrev.Body.Bytes(), &prev)
	themeStr := asString(prev["theme"])
	if prev["lockBaseRef"] != true || !strings.Contains(themeStr, "十四岁七玄门青衫") || !strings.Contains(themeStr, "架空北宋江湖门派") || !strings.Contains(themeStr, "参考主定妆图保持同一张脸") {
		t.Fatalf("unexpected face-locked asset preview: %+v", prev)
	}
}

// #334: Dedicated novel_book node in tpl_novel_promo_studio + Book Library rename (PATCH) and delete (DELETE).
func TestNovelBookLibraryPatchDeleteAndFourNodeTemplate(t *testing.T) {
	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()
	h := srv.Handler()

	// 1. Builtin tpl_novel_promo_studio must expose the 4-node pipeline starting with novel_book -> novel_source.
	rrTpl := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/template", nil)
	if rrTpl.Code != 200 {
		t.Fatalf("GET /api/docs/template failed: %d %s", rrTpl.Code, rrTpl.Body.String())
	}
	var tplOut struct {
		Items []struct {
			ID   string          `json:"id"`
			Data json.RawMessage `json:"data"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rrTpl.Body.Bytes(), &tplOut)
	foundBookNode := false
	for _, item := range tplOut.Items {
		if item.ID == "tpl_novel_promo_studio" {
			rawStr := string(item.Data)
			if rawStr == "" {
				rawStr = rrTpl.Body.String()
			}
			if strings.Contains(rawStr, `"novel_book"`) && strings.Contains(rawStr, `"from":"novel_book1","to":"novel_src1"`) {
				foundBookNode = true
			}
		}
	}
	if !foundBookNode && !(strings.Contains(rrTpl.Body.String(), `"novel_book"`) && strings.Contains(rrTpl.Body.String(), `"novel_book1"`)) {
		t.Fatalf("expected 4-node novel_book1 -> novel_src1 in tpl_novel_promo_studio, got %s", rrTpl.Body.String())
	}

	// 2. Import even a short novel into the Book Library, rename via PATCH, verify in GET list, then DELETE cleanly.
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "七玄门旧事",
		"fileName":    "qixuanmen.txt",
		"text":        "第一章 考核\n正午的日头把炼骨崖的石壁照得惨白，山脚下站着三十多个十来岁的孩子，韩立夹在人群最后头一言不发。",
		"windowRunes": 6000,
	})
	if rrImp.Code != 200 {
		t.Fatalf("import short novel failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)
	if impResp.Book.ID == "" || impResp.Book.Title != "七玄门旧事" {
		t.Fatalf("unexpected imported book: %+v", impResp.Book)
	}

	// Rename via PATCH /api/canvas/novel/books/{id}
	rrPatch := doReq(t, h, srv.Token, http.MethodPatch, "/api/canvas/novel/books/"+impResp.Book.ID, map[string]any{
		"title": "凡人修仙传·七玄门卷",
	})
	if rrPatch.Code != 200 {
		t.Fatalf("PATCH book title failed: %d %s", rrPatch.Code, rrPatch.Body.String())
	}
	rrList1 := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/novel/books", nil)
	if !strings.Contains(rrList1.Body.String(), "凡人修仙传·七玄门卷") {
		t.Fatalf("expected renamed book in list, got %s", rrList1.Body.String())
	}

	// Path traversal ID must be rejected
	rrBad := doReq(t, h, srv.Token, http.MethodDelete, "/api/canvas/novel/books/..%2Fbad", nil)
	if rrBad.Code == 200 {
		t.Fatalf("expected path traversal book id to be rejected")
	}

	// Delete via DELETE /api/canvas/novel/books/{id}
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/canvas/novel/books/"+impResp.Book.ID, nil)
	if rrDel.Code != 200 {
		t.Fatalf("DELETE book failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
	rrList2 := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/novel/books", nil)
	if strings.Contains(rrList2.Body.String(), impResp.Book.ID) {
		t.Fatalf("expected deleted book removed from list, got %s", rrList2.Body.String())
	}
}

func TestChapteredBookExactSingleChapterSlicing(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()
	h := srv.Handler()

	// Build a 4-chapter novel where each chapter is ~900 chars (well under 12,000-rune char_window).
	chapters := []struct {
		title  string
		marker string
	}{
		{"第一章 山边小村", "CH1_VILLAGE_MARKER"},
		{"第二章 青牛镇", "CH2_TOWN_MARKER"},
		{"第三章 七玄门考核", "CH3_SECT_MARKER"},
		{"第四章 神手谷墨大夫", "CH4_DOCTOR_MARKER"},
	}
	var sb strings.Builder
	for _, ch := range chapters {
		sb.WriteString(ch.title + "\n\n")
		sb.WriteString("本段起始标识：" + ch.marker + "。\n")
		for i := 0; i < 22; i++ {
			sb.WriteString("正午日头把土院地面烤得泛白，少年背着半人高的柴捆沿着泥土路往家走，听见堂屋里飘出断断续续的谈话声。\n")
		}
		sb.WriteString("\n")
	}

	// 1. Importing a chaptered book must default initialSlice strictly to Chapter 1 (no Chapter 2 bleed!).
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title": "凡人分章精准截取测试",
		"text":  sb.String(),
	})
	if rrImp.Code != 200 {
		t.Fatalf("import chaptered book failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book struct {
			ID            string `json:"id"`
			StructureKind string `json:"structureKind"`
			SegmentCount  int    `json:"segmentCount"`
		} `json:"book"`
		InitialSlice struct {
			SliceMode    string `json:"sliceMode"`
			Text         string `json:"text"`
			Label        string `json:"label"`
			SegmentStart int    `json:"segmentStart"`
			SegmentEnd   int    `json:"segmentEnd"`
		} `json:"initialSlice"`
	}
	if err := json.Unmarshal(rrImp.Body.Bytes(), &impResp); err != nil {
		t.Fatal(err)
	}
	if impResp.Book.StructureKind != "chapters" || impResp.Book.SegmentCount != 4 {
		t.Fatalf("expected chapters structure with 4 segments, got %+v", impResp.Book)
	}
	if impResp.InitialSlice.SliceMode != "segments" || impResp.InitialSlice.SegmentStart != 0 || impResp.InitialSlice.SegmentEnd != 0 {
		t.Fatalf("expected initialSlice in single-segment mode [0..0], got %+v", impResp.InitialSlice)
	}
	if !strings.Contains(impResp.InitialSlice.Text, "CH1_VILLAGE_MARKER") || strings.Contains(impResp.InitialSlice.Text, "CH2_TOWN_MARKER") {
		t.Fatalf("initialSlice must contain ONLY chapter 1 without chapter 2 bleed, got len=%d", len(impResp.InitialSlice.Text))
	}
	if !strings.Contains(impResp.InitialSlice.Label, "第一章 山边小村") {
		t.Fatalf("expected human-readable chapter title label, got %q", impResp.InitialSlice.Label)
	}

	// 2. Selecting strictly Chapter 2 (index 1..1) must return ONLY Chapter 2 (no Ch1, no Ch3).
	rrCh2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/"+impResp.Book.ID+"/slice", map[string]any{
		"mode":         "segments",
		"segmentStart": 1,
		"segmentEnd":   1,
	})
	if rrCh2.Code != 200 {
		t.Fatalf("slice chapter 2 failed: %d %s", rrCh2.Code, rrCh2.Body.String())
	}
	var ch2Resp struct {
		SliceMode        string `json:"sliceMode"`
		Text             string `json:"text"`
		Label            string `json:"label"`
		SegmentStart     int    `json:"segmentStart"`
		SegmentEnd       int    `json:"segmentEnd"`
		NextSegmentIndex int    `json:"nextSegmentIndex"`
		HasMore          bool   `json:"hasMore"`
	}
	_ = json.Unmarshal(rrCh2.Body.Bytes(), &ch2Resp)
	if ch2Resp.SliceMode != "segments" || ch2Resp.SegmentStart != 1 || ch2Resp.SegmentEnd != 1 || ch2Resp.NextSegmentIndex != 2 || !ch2Resp.HasMore {
		t.Fatalf("unexpected chapter 2 metadata: %+v", ch2Resp)
	}
	if !strings.Contains(ch2Resp.Text, "CH2_TOWN_MARKER") || strings.Contains(ch2Resp.Text, "CH1_VILLAGE_MARKER") || strings.Contains(ch2Resp.Text, "CH3_SECT_MARKER") {
		t.Fatalf("chapter 2 slice bled into adjacent chapters! text=%q", ch2Resp.Text[:minInt(240, len(ch2Resp.Text))])
	}

	// 3. Explicit 2-chapter span (index 1..2) includes Ch2 + Ch3 and excludes Ch4.
	rrSpan := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/"+impResp.Book.ID+"/slice", map[string]any{
		"mode":         "segments",
		"segmentStart": 1,
		"segmentEnd":   2,
	})
	if rrSpan.Code != 200 {
		t.Fatalf("slice span 2..3 failed: %d %s", rrSpan.Code, rrSpan.Body.String())
	}
	var spanResp struct {
		Text  string `json:"text"`
		Label string `json:"label"`
	}
	_ = json.Unmarshal(rrSpan.Body.Bytes(), &spanResp)
	if !strings.Contains(spanResp.Text, "CH2_TOWN_MARKER") || !strings.Contains(spanResp.Text, "CH3_SECT_MARKER") || strings.Contains(spanResp.Text, "CH4_DOCTOR_MARKER") {
		t.Fatalf("expected chapters 2..3 only, got label=%q", spanResp.Label)
	}

	// 4. Opening mode on chaptered book returns strictly Chapter 1.
	rrOpen := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/"+impResp.Book.ID+"/slice", map[string]any{
		"mode": "opening",
	})
	if rrOpen.Code != 200 {
		t.Fatalf("opening slice failed: %d %s", rrOpen.Code, rrOpen.Body.String())
	}
	var openResp struct {
		SliceMode string `json:"sliceMode"`
		Text      string `json:"text"`
	}
	_ = json.Unmarshal(rrOpen.Body.Bytes(), &openResp)
	if openResp.SliceMode != "segments" || !strings.Contains(openResp.Text, "CH1_VILLAGE_MARKER") || strings.Contains(openResp.Text, "CH2_TOWN_MARKER") {
		t.Fatalf("expected opening on chaptered book to return strictly chapter 1, got %+v", openResp)
	}
}

func TestNovelBookHistoryResolvesPreviousChapterStyle(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()
	h := srv.Handler()

	// 1. Import a fresh novel book (no previous chapters yet -> history should be absent).
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title": "凡人画风继承测试",
		"text":  "第一章 山边小村\n\n" + strings.Repeat("少年背着柴捆走在乡间泥土路上。", 40) + "\n\n第二章 七玄门\n\n" + strings.Repeat("三叔坐在堂屋里喝着茶。", 40),
	})
	if rrImp.Code != 200 {
		t.Fatalf("import book failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impOut struct {
		Book struct {
			ID      string            `json:"id"`
			History *NovelBookHistory `json:"history"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impOut)
	if impOut.Book.ID == "" {
		t.Fatalf("missing book id")
	}
	if impOut.Book.History != nil {
		t.Fatalf("expected nil history for brand-new book, got %+v", impOut.Book.History)
	}

	// 2. Save a canvas doc for Chapter 1 using style "S128".
	rrCv := doReq(t, h, srv.Token, http.MethodPut, "/api/docs/canvas/cv_style_inherit_1", map[string]any{
		"name": "凡人画风继承测试·第一章",
		"data": map[string]any{
			"format": 2,
			"nodes": []any{
				map[string]any{"id": "nb1", "type": "novel_book", "bookId": impOut.Book.ID, "novelTitle": "凡人画风继承测试", "eraSpec": "古代低武山村"},
				map[string]any{"id": "nbi1", "type": "novel_bible", "novelTitle": "凡人画风继承测试", "style": "S128", "narrativePov": "first_person"},
				map[string]any{"id": "nd1", "type": "novel_director", "style1": "S128"},
			},
			"edges": []any{},
		},
	})
	if rrCv.Code != 200 {
		t.Fatalf("save chapter 1 canvas failed: %d %s", rrCv.Code, rrCv.Body.String())
	}

	// 3. GET /api/canvas/novel/books & GET /api/canvas/novel/books/{id} must both expose history.style == "S128".
	rrGet := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/novel/books/"+impOut.Book.ID, nil)
	if rrGet.Code != 200 {
		t.Fatalf("get book failed: %d %s", rrGet.Code, rrGet.Body.String())
	}
	var getOut struct {
		Book struct {
			History *NovelBookHistory `json:"history"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrGet.Body.Bytes(), &getOut)
	if getOut.Book.History == nil || !getOut.Book.History.HasPreviousChapters || getOut.Book.History.Style != "S128" || getOut.Book.History.ChapterCount != 1 || getOut.Book.History.LastCanvasID != "cv_style_inherit_1" {
		t.Fatalf("expected canvas history with style S128, 1 chapter & lastCanvasId, got %+v", getOut.Book.History)
	}

	// 4. Save a serialized NovelProject with 2 chapters and style "S205" -> must resolve chapterCount=2 and style="S205".
	rrProj := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects", map[string]any{
		"title":        "凡人画风继承测试",
		"bookId":       impOut.Book.ID,
		"style":        "S205",
		"narrativePov": "third_person",
		"chapters": []map[string]any{
			{"id": "ch_1", "seq": 1, "title": "第一章 山边小村", "status": "done"},
			{"id": "ch_2", "seq": 2, "title": "第二章 七玄门", "status": "done"},
		},
	})
	if rrProj.Code != 200 {
		t.Fatalf("create novel project failed: %d %s", rrProj.Code, rrProj.Body.String())
	}

	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/novel/books", nil)
	if rrList.Code != 200 {
		t.Fatalf("list books failed: %d %s", rrList.Code, rrList.Body.String())
	}
	var listOut struct {
		Items []struct {
			ID      string            `json:"id"`
			History *NovelBookHistory `json:"history"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rrList.Body.Bytes(), &listOut)
	var found *NovelBookHistory
	for _, it := range listOut.Items {
		if it.ID == impOut.Book.ID {
			found = it.History
			break
		}
	}
	if found == nil || found.Style != "S205" || found.ChapterCount != 2 || found.ProjectID == "" {
		t.Fatalf("expected project history with style S205 & 2 chapters, got %+v", found)
	}
}

func TestPruneUnfeaturedEphemeralCharactersNeverEmptiesAll(t *testing.T) {
	bible := &NovelBible{
		Characters: []NovelCharacter{
			{ID: "c1", Name: "林晚", Scope: "ephemeral", Appearance: "浅杏色针织衫女孩"},
		},
	}
	// Outline only uses pronouns ("她"), never the explicit character name.
	got := pruneUnfeaturedEphemeralCharacters(bible, nil, "她推开咖啡馆的门，在雨夜里点了一杯热美式。")
	if len(got.Characters) != 1 || got.Characters[0].Name != "林晚" {
		t.Fatalf("expected sole character retained when outline uses pronouns, got %+v", got.Characters)
	}
}

func TestNovelAnalyzeRetriesWhenCharactersMissing(t *testing.T) {
	var calls int32
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		var content string
		if n == 1 {
			// Weak model returns episodes with empty characters array.
			content = `{"storyCore":"雨夜重逢","bible":{"title":"雨夜咖啡馆","characters":[]},"episodes":[{"title":"第1集：推门而入","outline":"暴雨夜林晚走进老街咖啡馆，遇见许久未见的店主顾沉。"}]}`
		} else {
			// Targeted character recovery retry succeeds.
			content = `{"characters":[{"name":"林晚","roleTag":"女主","scope":"core","appearance":"26岁齐肩黑发，米色风衣，手持透明雨伞"}]}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": content}}},
		})
	}))
	t.Cleanup(mockAPI.Close)

	srv, cancel := setupTestServer(t, "")
	defer cancel()
	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockretry",
			Name:    "MockRetry",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockAPI.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "txt-1", Label: "Txt 1", Kind: "text"}},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Set("provider:mockretry", "sk-test")

	longText := "十月的暴雨下了一整夜，老街尽头的木门咖啡馆还亮着一盏暖黄色的吊灯。二十六岁的林晚收起透明雨伞推门而入，米色风衣的肩头沾满雨水。吧台后的顾沉抬起头，手里还握着一把黄铜手冲壶，两人隔着氤氲的咖啡雾气对视了足足三秒。"
	h := srv.Handler()
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/analyze", map[string]any{
		"title":     "雨夜咖啡馆",
		"text":      longText,
		"splitMode": "single",
		"modelRef":  "mockretry:txt-1",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("analyze failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Bible    NovelBible `json:"bible"`
		Warnings []string   `json:"warnings"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&calls) < 2 {
		t.Fatalf("expected >= 2 LLM calls (character retry), got %d", calls)
	}
	if len(out.Bible.Characters) == 0 || out.Bible.Characters[0].Name != "林晚" {
		t.Fatalf("expected recovered character 林晚, got %+v", out.Bible.Characters)
	}
	if len(out.Warnings) != 0 {
		t.Fatalf("expected no zero-character warning after recovery, got %v", out.Warnings)
	}
}
