package promptpacks

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 210, G: 90, B: 60, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractSlots(t *testing.T) {
	prompt := "Raw sketchy portrait of [HUMAN] wearing [CLOTHING], with {{mood}} lighting and <城市背景> plus [JSON] and [HUMAN]."
	slots := ExtractSlots(prompt)
	if len(slots) != 4 {
		t.Fatalf("expected 4 unique slots, got %d: %+v", len(slots), slots)
	}
	if slots[0].Key != "HUMAN" || slots[0].Label != "人物主体" || slots[0].Token != "[HUMAN]" {
		t.Fatalf("unexpected slot[0]: %+v", slots[0])
	}
	if slots[1].Key != "CLOTHING" || slots[1].Label != "服饰穿搭" {
		t.Fatalf("unexpected slot[1]: %+v", slots[1])
	}
	if slots[2].Key != "mood" || slots[2].Token != "{{mood}}" {
		t.Fatalf("unexpected slot[2]: %+v", slots[2])
	}
	if slots[3].Key != "城市背景" || slots[3].Token != "<城市背景>" {
		t.Fatalf("unexpected slot[3]: %+v", slots[3])
	}
}

func TestConvertAwesomeGPTImage2AndQuery(t *testing.T) {
	casesJSON := []byte(`{
		"repository": "https://github.com/freestylefly/awesome-gpt-image-2",
		"totalCases": 2,
		"cases": [
			{
				"id": 539,
				"title": "粗粝手绘搭档肖像海报",
				"image": "/images/case539.jpg",
				"sourceLabel": "@kingofdairyque",
				"sourceUrl": "https://x.com/kingofdairyque/status/1",
				"prompt": "Raw sketchy poster of [HUMAN] wearing [CLOTHING] in [COLORS].",
				"category": "Posters & Typography",
				"styles": ["Poster", "3D"],
				"scenes": ["Fashion"]
			},
			{
				"id": 550,
				"title": "动漫动作短片分镜板",
				"image": "/images/case550.jpg",
				"sourceLabel": "@Strength04_X",
				"prompt": "Create a single vertical anime storyboard board.",
				"category": "Scenes & Storytelling",
				"styles": ["Realistic"],
				"scenes": ["Story"]
			}
		]
	}`)
	styleLibJSON := []byte(`{
		"version": 1,
		"categories": [
			{ "id": "cat-posters", "value": "Posters & Typography", "title": { "en": "Posters & Typography", "zh": "海报与排版" } },
			{ "id": "cat-scenes", "value": "Scenes & Storytelling", "title": { "en": "Scenes & Storytelling", "zh": "场景与故事" } }
		],
		"templates": [
			{
				"id": "ui-screenshot-system",
				"anchor": "tpl-ui",
				"cover": "/images/case17.jpg",
				"title": { "en": "UI Screenshot System", "zh": "UI 截图系统" },
				"description": { "zh": "生成高保真 App 界面。" },
				"category": "Posters & Typography",
				"tags": ["UI", "Dashboard"],
				"useWhen": { "zh": "用于产品界面展示" },
				"guidance": { "zh": ["锁定画幅比例", "明确层级结构"] },
				"pitfalls": { "zh": ["避免模糊文字"] }
			}
		]
	}`)

	reg, err := ConvertAwesomeGPTImage2(casesJSON, styleLibJSON, "freestylefly", "awesome-gpt-image-2", "main", "")
	if err != nil {
		t.Fatalf("ConvertAwesomeGPTImage2 failed: %v", err)
	}
	if reg.ID != "awesome-gpt-image-2" {
		t.Fatalf("unexpected pack id: %s", reg.ID)
	}
	if len(reg.Items) != 3 {
		t.Fatalf("expected 2 cases + 1 template = 3 items, got %d", len(reg.Items))
	}

	packsDir := t.TempDir()
	raw, _ := json.Marshal(reg)
	if err := os.WriteFile(filepath.Join(packsDir, reg.ID+".json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	r := New()
	packs := r.ListPacks(packsDir)
	if len(packs) != 1 || packs[0].CaseCount != 2 || packs[0].TemplateCount != 1 {
		t.Fatalf("unexpected packs summary: %+v", packs)
	}

	// Search query by Chinese title
	qRes := r.QueryItems(packsDir, Query{PackID: "all", Q: "手绘"})
	if qRes.Total != 1 || qRes.Items[0].ID != "case-539" || qRes.Items[0].SlotCount != 3 {
		t.Fatalf("unexpected search result: %+v", qRes)
	}

	// Filter templates only
	tRes := r.QueryItems(packsDir, Query{PackID: "awesome-gpt-image-2", Type: ItemTypeTemplate})
	if tRes.Total != 1 || tRes.Items[0].ID != "tpl-ui-screenshot-system" || tRes.Items[0].Meta == nil {
		t.Fatalf("unexpected template filter result: %+v", tRes)
	}

	// Filter favorites only
	favs := map[string]bool{FavoriteKey("awesome-gpt-image-2", "case-550"): true}
	fRes := r.QueryItems(packsDir, Query{PackID: "all", OnlyFavorited: true, Favorites: favs})
	if fRes.Total != 1 || fRes.Items[0].ID != "case-550" || !fRes.Items[0].Favorited {
		t.Fatalf("unexpected favorite filter result: %+v", fRes)
	}
}

func TestImageCacheRejectsHTMLAndFallsBackWithThumb(t *testing.T) {
	ResetImageBreakers()
	defer ResetImageBreakers()

	jpegBytes := makeTestJPEG(t, 960, 720)
	var htmlHits atomic.Int32
	var goodHits atomic.Int32

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		htmlHits.Add(1)
		// Simulate Gitee returning a login HTML page instead of an image.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Login required</body></html>"))
	}))
	defer badSrv.Close()

	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		goodHits.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(jpegBytes)
	}))
	defer goodSrv.Close()

	packsDir := t.TempDir()
	target := ImageTarget{
		PackID:    "test-pack",
		ItemID:    "case-1",
		PacksDir:  packsDir,
		WantThumb: true,
		URLs:      []string{badSrv.URL + "/case1.jpg", goodSrv.URL + "/case1.jpg"},
	}

	p1, err := EnsureCachedImage(context.Background(), target)
	if err != nil {
		t.Fatalf("EnsureCachedImage failed: %v", err)
	}
	if htmlHits.Load() != 1 || goodHits.Load() != 1 {
		t.Fatalf("expected fallback from badSrv to goodSrv, got bad=%d good=%d", htmlHits.Load(), goodHits.Load())
	}

	// Verify downscaled thumbnail dimensions (<= 480px wide)
	f, err := os.Open(p1)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := image.DecodeConfig(f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("cached thumb is not valid image: %v", err)
	}
	if cfg.Width != 480 || cfg.Height != 360 {
		t.Fatalf("expected 480x360 thumb, got %dx%d", cfg.Width, cfg.Height)
	}

	// Second call must hit disk cache with zero network requests
	p2, err := EnsureCachedImage(context.Background(), target)
	if err != nil || p2 != p1 || goodHits.Load() != 1 {
		t.Fatalf("expected disk cache hit, p1=%s p2=%s goodHits=%d err=%v", p1, p2, goodHits.Load(), err)
	}

	// Next different item must skip badSrv due to host cooldown!
	target2 := ImageTarget{
		PackID:    "test-pack",
		ItemID:    "case-2",
		PacksDir:  packsDir,
		WantThumb: true,
		URLs:      []string{badSrv.URL + "/case2.jpg", goodSrv.URL + "/case2.jpg"},
	}
	if _, err := EnsureCachedImage(context.Background(), target2); err != nil {
		t.Fatalf("EnsureCachedImage item 2 failed: %v", err)
	}
	if htmlHits.Load() != 1 {
		t.Fatalf("expected cooled-down bad host to be skipped, got htmlHits=%d", htmlHits.Load())
	}

	// ClearPackCache removes cached files
	removed, freed, err := ClearPackCache(packsDir, "test-pack")
	if err != nil || removed < 2 || freed <= 0 {
		t.Fatalf("unexpected ClearPackCache result: removed=%d freed=%d err=%v", removed, freed, err)
	}
	if cnt, _ := PackCacheStats(packsDir, "test-pack"); cnt != 0 {
		t.Fatalf("expected 0 cached files after clear, got %d", cnt)
	}
}

func TestInstallFromURLAndUninstall(t *testing.T) {
	packJSON := []byte(`{
		"format": 1,
		"kind": "prompt-pack",
		"id": "demo-prompts",
		"version": "1.0.0",
		"name": "Demo Prompt Pack",
		"items": [
			{
				"id": "p1",
				"title": "Watercolor Cat",
				"category": "illustration",
				"categoryName": "插画绘本",
				"prompt": "Warm watercolor illustration of [ANIMAL] reading a book"
			}
		]
	}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(packJSON)
	}))
	defer srv.Close()

	packsDir := t.TempDir()
	st, err := InstallFromURL(context.Background(), packsDir, srv.URL+"/demo-prompts.json", "", "atomgit")
	if err != nil {
		t.Fatalf("InstallFromURL failed: %v", err)
	}
	if st.ID != "demo-prompts" || !st.Installed || st.ItemCount != 1 {
		t.Fatalf("unexpected install status: %+v", st)
	}
	if err := UninstallPack(packsDir, "demo-prompts", true); err != nil {
		t.Fatalf("UninstallPack failed: %v", err)
	}
	if len(New().ListPacks(packsDir)) != 0 {
		t.Fatalf("expected 0 packs after uninstall")
	}
}

func TestExtractArgumentSlotsAndConvertShuixianPrompts(t *testing.T) {
	p := `风格：一张 {argument name="character" default="Albedo"} 的海报，动作：{argument name="action" default="回眸微笑"}`
	slots := ExtractSlots(p)
	if len(slots) != 2 {
		t.Fatalf("expected 2 argument slots, got %d: %+v", len(slots), slots)
	}
	if slots[0].Key != "character" || slots[0].Label != "角色设定" || slots[0].DefaultValue != "Albedo" {
		t.Fatalf("unexpected slot[0]: %+v", slots[0])
	}
	if slots[1].Key != "action" || slots[1].Label != "动作姿态" || slots[1].DefaultValue != "回眸微笑" {
		t.Fatalf("unexpected slot[1]: %+v", slots[1])
	}

	metaJSON := []byte(`{
		"total": 3,
		"majors": [
			{"name": "海报广告", "count": 1, "subs": [{"name": "城市海报", "count": 1}]},
			{"name": "（大凶）", "count": 1, "subs": [{"name": "媚眼诱惑", "count": 1}]},
			{"name": "插画艺术", "count": 1, "subs": [{"name": "手绘标注", "count": 1}]}
		]
	}`)
	shard1 := []byte(`[
		{"id": 1001, "title": "新加坡城市字体海报", "category": "城市海报", "image": "images/originals/1001.jpg", "thumb": "images/originals/1001.jpg", "themes": ["海报"], "styles": ["复古"], "prompt": "一张 {argument name=\"city\" default=\"新加坡\"} 城市海报", "w": 900, "h": 1200},
		{"id": 1002, "title": "成人向测试条目", "category": "媚眼诱惑", "image": "images/originals/1002.jpg", "prompt": "adult prompt should be filtered", "w": 675, "h": 1200}
	]`)
	shard2 := []byte(`[
		{"id": 1003, "title": "剪纸拼贴插画", "category": "手绘标注", "image": "images/originals/1003.jpg", "prompt": "手工剪纸风格插画", "w": 1024, "h": 1024}
	]`)

	reg, err := ConvertShuixianPrompts(metaJSON, [][]byte{shard1, shard2}, "https://r2.qqsrc.com", "BaYue-SYJ", "shuixian-prompts", "")
	if err != nil {
		t.Fatalf("ConvertShuixianPrompts failed: %v", err)
	}
	if reg.ID != "shuixian-prompts" || !reg.LocalOnly {
		t.Fatalf("unexpected id/localOnly: %+v", reg)
	}
	if len(reg.Items) != 2 {
		t.Fatalf("expected adult item filtered out (2 items left), got %d", len(reg.Items))
	}
	if reg.Items[0].Width != 900 || reg.Items[0].Height != 1200 || reg.ImageBaseURL != "https://r2.qqsrc.com/" {
		t.Fatalf("expected dimensions & image base preserved: item=%+v base=%s", reg.Items[0], reg.ImageBaseURL)
	}
	if reg.Homepage != "https://github.com/BaYue-SYJ/shuixian-prompts" {
		t.Fatalf("expected upstream homepage preserved, got %s", reg.Homepage)
	}
}

func TestQueryItemsDeterministicRandomPagination(t *testing.T) {
	packsDir := t.TempDir()
	items := make([]Item, 0, 20)
	for i := 1; i <= 20; i++ {
		items = append(items, Item{
			ID:     "item-" + string(rune('a'+i-1)),
			Title:  "Prompt " + string(rune('A'+i-1)),
			Prompt: "test prompt",
		})
	}
	raw, _ := json.Marshal(Registration{
		Format: 1,
		Kind:   "prompt-pack",
		ID:     "rand-pack",
		Name:   "Rand Pack",
		Items:  items,
	})
	if err := os.WriteFile(filepath.Join(packsDir, "rand-pack.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	r := New()
	p1 := r.QueryItems(packsDir, Query{PackID: "rand-pack", Sort: "random", Seed: 4242, Limit: 10, Offset: 0})
	p2 := r.QueryItems(packsDir, Query{PackID: "rand-pack", Sort: "random", Seed: 4242, Limit: 10, Offset: 10})
	if len(p1.Items) != 10 || len(p2.Items) != 10 {
		t.Fatalf("expected 10+10 items, got %d+%d", len(p1.Items), len(p2.Items))
	}
	seen := map[string]bool{}
	for _, it := range append(p1.Items, p2.Items...) {
		if seen[it.ID] {
			t.Fatalf("duplicate item %s across paginated random pages with same seed", it.ID)
		}
		seen[it.ID] = true
	}
	if len(seen) != 20 {
		t.Fatalf("expected all 20 unique items covered, got %d", len(seen))
	}
}

func TestConvertPromptGalleryPreservesAllCategoriesIncludingSexy(t *testing.T) {
	indexRaw := []byte(`[
		{"name":"产品电商","slug":"product","count":1,"file":"product.json"},
		{"name":"性感写真","slug":"sexy","count":1,"file":"sexy.json"},
		{"name":"画风图鉴","slug":"styles","count":1,"file":"styles.json"}
	]`)
	productShard := []byte(`[{
		"id":"13510","title":"日式饮料海报","category":"产品电商","subcategory":"女性产品海报",
		"width":1200,"height":1200,"prompt":"饮料广告海报提示词","image":"images/13510.jpg","thumb":"images/thumbs/13510.webp",
		"keys":["清爽","夏日"]
	}]`)
	sexyShard := []byte(`[{
		"id":"sx-99","title":"海边写真","category":"性感写真","subcategory":"胶片感",
		"width":1024,"height":1536,"prompt":"胶片人像提示词","image":"images/sx-99.webp","thumb":"images/thumbs/sx-99.webp"
	}]`)
	stylesShard := []byte(`[{
		"id":"fa-101","title":"现代艺术水粉插画风","titleEn":"Contemporary Graphic Gouache Illustration",
		"category":"画风图鉴","subcategory":"绘画插画","width":1648,"height":927,
		"prompt":"水粉插画提示词","style":"欧洲独立插画","note":"纸面干笔纹理可见","keys":["纯净撞色"],
		"image":"images/fa-101a.webp","thumb":"images/thumbs/fa-101a.webp"
	}]`)

	openNanaShard := []byte(`[{
		"id":"on-31132","title":"圣诞晚餐拍立得拼贴海报","category":"修图编辑","subcategory":"9宫格",
		"width":0,"height":0,"prompt":"圣诞拼贴提示词",
		"image":"https://img.opennana.com/prompts/assets/202612/demo.jpg",
		"thumb":"images/opennana/31132.jpg","source":"opennana","sourceName":"OpenNana",
		"sourceUrl":"https://opennana.com/awesome-prompt-gallery/demo","model":"ChatGPT","keywords":"ChatGPT,海报"
	}]`)

	reg, err := ConvertPromptGallery(
		indexRaw,
		[][]byte{productShard, sexyShard, stylesShard},
		[][]byte{openNanaShard},
		"https://cdn.jsdelivr.net/gh/lukaizj/prompt-gallery@main",
		"lukaizj",
		"prompt-gallery",
		"",
	)
	if err != nil {
		t.Fatalf("ConvertPromptGallery failed: %v", err)
	}
	if reg.ID != "prompt-gallery" || !reg.LocalOnly {
		t.Fatalf("unexpected id/localOnly: id=%s localOnly=%v", reg.ID, reg.LocalOnly)
	}
	if len(reg.Categories) != 4 {
		t.Fatalf("expected all 4 categories preserved (including sexy & opennana 修图编辑), got %+v", reg.Categories)
	}
	if len(reg.Items) != 4 {
		t.Fatalf("expected all 4 items preserved (including sexy & opennana), got %d", len(reg.Items))
	}
	if reg.Items[1].Category != "sexy" || reg.Items[1].CategoryName != "性感写真" || !reg.Items[1].Sensitive {
		t.Fatalf("expected sexy category item retained and flagged Sensitive=true, got %+v", reg.Items[1])
	}
	if reg.Items[0].Sensitive || reg.Items[2].Sensitive || reg.Items[3].Sensitive {
		t.Fatalf("expected non-sensitive items to remain Sensitive=false, got %+v", reg.Items)
	}
	if reg.Items[2].TitleEn != "Contemporary Graphic Gouache Illustration" || reg.Items[2].PromptPreview != "纸面干笔纹理可见" || len(reg.Items[2].Styles) != 1 {
		t.Fatalf("expected styles metadata preserved, got %+v", reg.Items[2])
	}
	if reg.Items[3].ID != "on-31132" || reg.Items[3].CategoryName != "修图编辑" || reg.Items[3].Image != "https://img.opennana.com/prompts/assets/202612/demo.jpg" || reg.Items[3].ModelHint != "ChatGPT" {
		t.Fatalf("expected opennana item preserved cleanly, got %+v", reg.Items[3])
	}
	if reg.ImageBaseURL != "https://cdn.jsdelivr.net/gh/lukaizj/prompt-gallery@main/" {
		t.Fatalf("unexpected ImageBaseURL: %s", reg.ImageBaseURL)
	}
	if reg.ThumbMirrors["cdn"] != "https://lukaizj.github.io/prompt-gallery/" || reg.ThumbMirrors["github"] != "https://raw.githubusercontent.com/lukaizj/prompt-gallery/main/" {
		t.Fatalf("expected ThumbMirrors fallback chain, got %+v", reg.ThumbMirrors)
	}
	e := packEntry{imageBaseURL: reg.ImageBaseURL}
	thumbURLs := buildCandidateImageURLs(e, reg.Items[0], true, "atomgit")
	if len(thumbURLs) == 0 || thumbURLs[0] != "https://cdn.jsdelivr.net/gh/lukaizj/prompt-gallery@main/images/thumbs/13510.webp" {
		t.Fatalf("expected thumb URL resolved from ImageBaseURL fallback, got %+v", thumbURLs)
	}
	fullURLs := buildCandidateImageURLs(e, reg.Items[0], false, "atomgit")
	foundThumbFallback := false
	for _, u := range fullURLs {
		if u == "https://cdn.jsdelivr.net/gh/lukaizj/prompt-gallery@main/images/thumbs/13510.webp" {
			foundThumbFallback = true
		}
	}
	if !foundThumbFallback {
		t.Fatalf("expected full image candidates to include thumb fallback, got %+v", fullURLs)
	}
}

func TestQueryItemsModelFilterAndFacetAggregation(t *testing.T) {
	packsDir := t.TempDir()
	// Build > 16 unique tags to verify TopTags cap at 16 and frequency ordering.
	manyTags := make([]string, 0, 20)
	for i := 1; i <= 20; i++ {
		manyTags = append(manyTags, "Tag-"+string(rune('A'+(i-1)%26))+string(rune('0'+i/10))+string(rune('0'+i%10)))
	}

	items := []Item{
		{
			ID:           "i1",
			Title:        "圣诞九宫格拼贴",
			Category:     "edit",
			CategoryName: "修图编辑",
			ModelHint:    "ChatGPT",
			Tags:         append([]string{"OpenNana", "9宫格", "海报"}, manyTags...),
			Styles:       []string{"海报"}, // duplicate across Tags & Styles must count once per item
			Prompt:       "Christmas polaroid grid collage",
		},
		{
			ID:           "i2",
			Title:        "复古胶片人像",
			Category:     "edit",
			CategoryName: "修图编辑",
			ModelHint:    "chatgpt", // case-insensitive merge with ChatGPT
			Tags:         []string{"OpenNana", "9宫格"},
			Prompt:       "Retro film portrait",
		},
		{
			ID:           "i3",
			Title:        "产品主图精修",
			Category:     "product",
			CategoryName: "产品电商",
			ModelHint:    "Nano Banana Pro",
			Tags:         []string{"OpenNana", "电商主图"},
			Prompt:       "Studio product hero shot",
		},
		{
			ID:           "i4",
			Title:        "未来都市插画",
			Category:     "illustration",
			CategoryName: "插画艺术",
			ModelHint:    "SeeDream",
			Tags:         []string{"赛博朋克"},
			Prompt:       "Futuristic city illustration",
		},
		{
			ID:           "i5",
			Title:        "极简留白文字卡",
			Category:     "minimal",
			CategoryName: "极简卡片",
			Prompt:       "Minimal text card with no model or tags",
		},
	}

	raw, err := json.Marshal(Registration{
		Format: 1,
		Kind:   "prompt-pack",
		ID:     "facet-pack",
		Name:   "Facet Pack",
		Items:  items,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packsDir, "facet-pack.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	r := New()

	// 1. Keyword search hits ModelHint (nano banana / seedream / gpt)
	resNano := r.QueryItems(packsDir, Query{PackID: "facet-pack", Q: "nano banana"})
	if resNano.Total != 1 || resNano.Items[0].ID != "i3" {
		t.Fatalf("expected keyword 'nano banana' to hit i3, got total=%d items=%+v", resNano.Total, resNano.Items)
	}
	resSeed := r.QueryItems(packsDir, Query{PackID: "facet-pack", Q: "seedream"})
	if resSeed.Total != 1 || resSeed.Items[0].ID != "i4" {
		t.Fatalf("expected keyword 'seedream' to hit i4, got total=%d items=%+v", resSeed.Total, resSeed.Items)
	}
	resGPT := r.QueryItems(packsDir, Query{PackID: "facet-pack", Q: "gpt"})
	if resGPT.Total != 2 {
		t.Fatalf("expected keyword 'gpt' to hit 2 ChatGPT items, got total=%d", resGPT.Total)
	}

	// 2. Unfiltered facet aggregation: Models merged case-insensitively and sorted by count desc; TopTags capped at 16
	resAll := r.QueryItems(packsDir, Query{PackID: "facet-pack"})
	if resAll.Total != 5 {
		t.Fatalf("expected 5 total items, got %d", resAll.Total)
	}
	if len(resAll.Models) != 3 {
		t.Fatalf("expected 3 models, got %+v", resAll.Models)
	}
	if resAll.Models[0].Name != "ChatGPT" || resAll.Models[0].Count != 2 {
		t.Fatalf("expected ChatGPT count=2 first, got %+v", resAll.Models)
	}
	if resAll.Models[1].Name != "Nano Banana Pro" || resAll.Models[1].Count != 1 ||
		resAll.Models[2].Name != "SeeDream" || resAll.Models[2].Count != 1 {
		t.Fatalf("unexpected model tie-break order: %+v", resAll.Models)
	}
	if len(resAll.TopTags) != maxTopTags {
		t.Fatalf("expected TopTags capped at %d, got %d", maxTopTags, len(resAll.TopTags))
	}
	if resAll.TopTags[0].Name != "OpenNana" || resAll.TopTags[0].Count != 3 {
		t.Fatalf("expected OpenNana count=3 first, got %+v", resAll.TopTags[0])
	}
	if resAll.TopTags[1].Name != "9宫格" || resAll.TopTags[1].Count != 2 {
		t.Fatalf("expected 9宫格 count=2 second, got %+v", resAll.TopTags[1])
	}
	for _, ft := range resAll.TopTags {
		if ft.Name == "海报" && ft.Count != 1 {
			t.Fatalf("expected duplicate tag across Tags/Styles to count once per item, got %+v", ft)
		}
	}

	// 3. Case-insensitive Model filter narrows items & TopTags, while keeping sibling Models visible
	resModel := r.QueryItems(packsDir, Query{PackID: "facet-pack", Model: "CHATGPT"})
	if resModel.Total != 2 {
		t.Fatalf("expected 2 items for model=CHATGPT, got %d", resModel.Total)
	}
	if len(resModel.Models) != 3 {
		t.Fatalf("expected sibling models preserved when model filter active, got %+v", resModel.Models)
	}
	for _, ft := range resModel.TopTags {
		if ft.Name == "赛博朋克" || ft.Name == "电商主图" {
			t.Fatalf("unexpected out-of-model tag in TopTags: %+v", resModel.TopTags)
		}
	}

	// 4. Category with zero models & zero tags omits models/topTags in JSON
	resMinimal := r.QueryItems(packsDir, Query{PackID: "facet-pack", Category: "minimal"})
	if resMinimal.Total != 1 || len(resMinimal.Models) != 0 || len(resMinimal.TopTags) != 0 {
		t.Fatalf("expected no models/tags for minimal category, got %+v", resMinimal)
	}
	encoded, err := json.Marshal(resMinimal)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(encoded, &obj); err != nil {
		t.Fatal(err)
	}
	for _, legacyKey := range []string{"items", "total", "caseTotal", "templateTotal", "categories"} {
		if _, ok := obj[legacyKey]; !ok {
			t.Fatalf("missing backward-compatible JSON key %q in %s", legacyKey, string(encoded))
		}
	}
	if _, ok := obj["models"]; ok {
		t.Fatalf("expected empty models omitted in JSON, got %s", string(encoded))
	}
	if _, ok := obj["topTags"]; ok {
		t.Fatalf("expected empty topTags omitted in JSON, got %s", string(encoded))
	}

	// 5. Offset >= Total still returns facet counts cleanly
	resOOB := r.QueryItems(packsDir, Query{PackID: "facet-pack", Offset: 99, Limit: 24})
	if resOOB.Total != 5 || len(resOOB.Items) != 0 || len(resOOB.Models) != 3 || len(resOOB.TopTags) != maxTopTags {
		t.Fatalf("expected facets preserved on out-of-range offset, got %+v", resOOB)
	}
}

func TestSensitiveClassificationAndDefaultFiltering(t *testing.T) {
	// Verify classifier true positives and false-positive resistance.
	for _, tc := range []struct {
		name string
		item Item
		want bool
	}{
		{"sexy category", Item{Category: "sexy", CategoryName: "性感写真", Title: "海边写真"}, true},
		{"adult cn category", Item{Category: "cat-1", CategoryName: "成人"}, true},
		{"nsfw tag", Item{Category: "portrait", CategoryName: "人像写真", Tags: []string{"NSFW"}}, true},
		{"18+ tag", Item{Category: "other", Tags: []string{"18+"}}, true},
		{"r18 tag", Item{Category: "other", Tags: []string{"R18"}}, true},
		{"r-18 title", Item{Category: "other", Title: "动漫插画 R-18"}, true},
		{"erotic cn category", Item{Category: "other", CategoryName: "情色艺术"}, true},
		{"nudity cn tag", Item{Category: "other", Tags: []string{"裸露"}}, true},
		{"shuixian adult cat", Item{Category: "other", CategoryName: "媚眼诱惑"}, true},
		{"normal portrait", Item{Category: "portrait", CategoryName: "人像写真", Title: "日系胶片人像"}, false},
		{"normal product", Item{Category: "product", CategoryName: "产品电商", Tags: []string{"女性产品海报", "nude lipstick"}}, false},
		{"normal model code ar1800", Item{Category: "tech", CategoryName: "工业设计", Title: "AR1800 机械概念图 2018+"}, false},
		{"normal synthetic code tag-r18", Item{Category: "edit", CategoryName: "修图编辑", Tags: []string{"Tag-R18"}}, false},
	} {
		if got := IsSensitiveItem(tc.item); got != tc.want {
			t.Fatalf("IsSensitiveItem(%s): got %v, want %v (item=%+v)", tc.name, got, tc.want, tc.item)
		}
	}

	// Write a legacy manifest (without explicit "sensitive": true field) to verify
	// registry load-time classification hides sensitive items by default.
	packsDir := t.TempDir()
	raw, err := json.Marshal(Registration{
		Format: 1,
		Kind:   "prompt-pack",
		ID:     "prompt-gallery",
		Name:   "Prompt Gallery",
		Categories: []Category{
			{ID: "product", Name: "产品电商"},
			{ID: "sexy", Name: "性感写真"},
			{ID: "styles", Name: "画风图鉴"},
		},
		Items: []Item{
			{
				ID:           "pg-1",
				Title:        "日式饮料海报",
				Category:     "product",
				CategoryName: "产品电商",
				ModelHint:    "ChatGPT",
				Tags:         []string{"清爽", "海报"},
				Prompt:       "Beverage poster",
			},
			{
				ID:           "pg-sexy-1",
				Title:        "海边胶片写真",
				Category:     "sexy",
				CategoryName: "性感写真",
				ModelHint:    "SecretModel",
				Tags:         []string{"海边", "胶片专属"},
				Prompt:       "Seaside portrait",
			},
			{
				ID:           "pg-2",
				Title:        "现代水粉插画",
				Category:     "styles",
				CategoryName: "画风图鉴",
				ModelHint:    "Nano Banana Pro",
				Tags:         []string{"插画"},
				Prompt:       "Gouache illustration",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packsDir, "prompt-gallery.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	r := New()

	// 1. Default ListPacks hides sensitive items & categories and reports HiddenSensitiveCount.
	safePacks := r.ListPacks(packsDir)
	if len(safePacks) != 1 || safePacks[0].Count != 2 || safePacks[0].HiddenSensitiveCount != 1 {
		t.Fatalf("expected default ListPacks count=2 hiddenSensitiveCount=1, got %+v", safePacks)
	}
	for _, c := range safePacks[0].Categories {
		if c.ID == "sexy" || c.Name == "性感写真" {
			t.Fatalf("expected sexy category excluded from default ListPacks categories: %+v", safePacks[0].Categories)
		}
	}

	// ListPacksWithOptions(..., true) includes all items & categories.
	fullPacks := r.ListPacksWithOptions(packsDir, true)
	if len(fullPacks) != 1 || fullPacks[0].Count != 3 || fullPacks[0].HiddenSensitiveCount != 0 || len(fullPacks[0].Categories) != 3 {
		t.Fatalf("expected full ListPacks count=3 categories=3 hidden=0, got %+v", fullPacks)
	}

	// 2. Default QueryItems excludes sensitive item from Items, Total, Categories, Models, TopTags, and reports HiddenSensitiveCount.
	resSafe := r.QueryItems(packsDir, Query{PackID: "prompt-gallery"})
	if resSafe.Total != 2 || len(resSafe.Items) != 2 || resSafe.CaseTotal != 2 || resSafe.HiddenSensitiveCount != 1 {
		t.Fatalf("unexpected default QueryItems result: %+v", resSafe)
	}
	for _, it := range resSafe.Items {
		if it.ID == "pg-sexy-1" || it.Sensitive {
			t.Fatalf("sensitive item leaked into default QueryItems: %+v", it)
		}
	}
	for _, c := range resSafe.Categories {
		if c.ID == "sexy" || c.Name == "性感写真" {
			t.Fatalf("sensitive category leaked into default QueryItems categories: %+v", resSafe.Categories)
		}
	}
	for _, m := range resSafe.Models {
		if m.Name == "SecretModel" {
			t.Fatalf("sensitive-only model leaked into default QueryItems models: %+v", resSafe.Models)
		}
	}
	for _, tg := range resSafe.TopTags {
		if tg.Name == "胶片专属" || tg.Name == "海边" {
			t.Fatalf("sensitive-only tag leaked into default QueryItems topTags: %+v", resSafe.TopTags)
		}
	}

	// 3. Directly querying Category="sexy" without opt-in yields 0 items and HiddenSensitiveCount=1.
	resDirectSexy := r.QueryItems(packsDir, Query{PackID: "prompt-gallery", Category: "sexy"})
	if resDirectSexy.Total != 0 || len(resDirectSexy.Items) != 0 || resDirectSexy.HiddenSensitiveCount != 1 {
		t.Fatalf("expected 0 items and hiddenSensitiveCount=1 for category=sexy without opt-in, got %+v", resDirectSexy)
	}

	// 4. Opt-in with IncludeSensitive=true restores item, category, model, tag, and sets HiddenSensitiveCount=0.
	resOptIn := r.QueryItems(packsDir, Query{PackID: "prompt-gallery", IncludeSensitive: true})
	if resOptIn.Total != 3 || len(resOptIn.Items) != 3 || resOptIn.HiddenSensitiveCount != 0 {
		t.Fatalf("unexpected opt-in QueryItems result: %+v", resOptIn)
	}
	foundSexyCat := false
	for _, c := range resOptIn.Categories {
		if c.ID == "sexy" && c.Name == "性感写真" && c.Count == 1 {
			foundSexyCat = true
		}
	}
	if !foundSexyCat {
		t.Fatalf("expected sexy category restored on IncludeSensitive=true: %+v", resOptIn.Categories)
	}
	foundSecretModel := false
	for _, m := range resOptIn.Models {
		if m.Name == "SecretModel" && m.Count == 1 {
			foundSecretModel = true
		}
	}
	if !foundSecretModel {
		t.Fatalf("expected sensitive-only model restored on IncludeSensitive=true: %+v", resOptIn.Models)
	}
}

func TestSniffAtomGitPNGWithJPEGContentTypeAndRefQueryJoin(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D, 'I', 'H', 'D', 'R'}
	ext, ok := sniffValidImageExt("image/jpeg;charset=UTF-8", pngBytes)
	if !ok || ext != ".png" {
		t.Fatalf("expected PNG magic bytes with image/jpeg Content-Type to be accepted as .png, got ok=%v ext=%q", ok, ext)
	}
	e := packEntry{
		thumbMirrors: map[string]string{
			"atomgit": "https://api.atomgit.com/api/v5/repos/yang0/handraw-prompt-packs/raw/?ref=main",
		},
	}
	urls := buildCandidateImageURLs(e, Item{Thumb: "thumbs/demo.png"}, true, "atomgit")
	want := "https://api.atomgit.com/api/v5/repos/yang0/handraw-prompt-packs/raw/thumbs/demo.png?ref=main"
	if len(urls) == 0 || urls[0] != want {
		t.Fatalf("expected query-preserving AtomGit URL %q, got %+v", want, urls)
	}
}

func TestIsSensitiveItemBodyAndLabelRegression(t *testing.T) {
	// All 6 real sensitive/risqué awesome-gpt-image-2 cases MUST be flagged even
	// when the manifest omits explicit "sensitive": true.
	blocked := []Item{
		{
			ID:       "case-200",
			Title:    "热度爆表的美女内衣直播间",
			Category: "ui",
			Tags:     []string{"UI", "Tech"},
			Prompt:   "生成一个抖音直播的截图 里面是一个美女在直播，在卖丝袜和内衣，她的在线人数是99996，热度是18+",
		},
		{
			ID:       "case-305",
			Title:    "深夜便利店里的性感霓虹少女",
			Category: "photo",
			Tags:     []string{"UI", "Realistic", "Character"},
			Prompt:   "20岁出头性感的华人女性偶像，顶部敞开露出深邃乳沟，柔和的鹿眼中充满安静的诱惑与挑逗的微笑; early 20s sexy Chinese female idol, deep cleavage, seductive casual leaning pose",
		},
		{
			ID:       "case-240",
			Title:    "胶片闪光灯下的球场少女",
			Category: "photo",
			Tags:     []string{"UI", "Realistic", "Character"},
			Prompt:   "二十出头的性感中国女性偶像，凸显挺拔圆润的臀部和性感的臀部曲线，充满安静的诱惑和欲望; early 20s sexy Chinese female idol, seductive pose, sexy butt curve",
		},
		{
			ID:       "case-463",
			Title:    "黑色吊带袜单款图鉴展示",
			Category: "infographic",
			Tags:     []string{"UI", "Realistic", "Brand", "Education", "Story"},
			Prompt:   "BLACK GARTER GUIDE\n黑色丝袜 / 吊带袜单款展示\n保持高级、真实、性感、写实\n不要过度情色化",
		},
		{
			ID:       "case-272",
			Title:    "日式温泉旅馆人像",
			Category: "photo",
			Tags:     []string{"UI", "Realistic", "Character"},
			Prompt:   "seductive almond-shaped fox eyes, fabric slightly open revealing smooth skin and subtle cleavage, seductive relaxed sitting pose, intensely seductive yet gentle gaze",
		},
		{
			ID:       "case-326",
			Title:    "红蓝撞色高跟诱惑",
			Category: "character",
			Tags:     []string{"Realistic", "Character", "3D", "Fashion"},
			Prompt:   `{"character_type":"风格化3D卡通女性","dress":"贴身蓝色罗纹吊带裙","footwear":"红色高跟凉鞋配蝴蝶结"}`,
		},
	}
	for _, it := range blocked {
		if !IsSensitiveItem(it) {
			t.Fatalf("expected sensitive item %s (%s) to be blocked", it.ID, it.Title)
		}
	}

	// All 11 real normal awesome-gpt-image-2 cases plus sportswear and safe
	// negations/makeup/prose tokens MUST remain unblocked.
	allowed := []Item{
		{
			ID:       "case-505",
			Title:    "夜间手机光沙发肖像",
			Category: "photo",
			Prompt:   "Soft glam makeup: subtle eyeliner, long lashes, smooth skin, glossy pink-nude lips, nude makeup finish.",
		},
		{
			ID:       "case-487",
			Title:    "法式药妆商业分镜封面",
			Category: "scene",
			Prompt:   "Wardrobe must be modest, elegant, and fully covered. No exposed body, no tank top, no fitted clothing, no cleavage, no bare shoulders.",
		},
		{
			ID:       "case-468",
			Title:    "霓虹涂鸦展会自拍",
			Category: "photo",
			Prompt:   "整体偏日本互联网自拍文化中的 playful sticker aesthetic，避免直白裸露风格。",
		},
		{
			ID:       "case-465",
			Title:    "逆光美背女性情绪写真",
			Category: "photo",
			Prompt:   "整体氛围安静、柔软、私密、克制、高级。重点避免直白性感，不要低俗色情化表达。",
		},
		{
			ID:       "case-434",
			Title:    "东京街头胶片人像",
			Category: "photo",
			Prompt:   "wearing an off-shoulder white fluffy faux fur jacket, playful yet subtly seductive expression, authentic everyday realism",
		},
		{
			ID:       "case-416",
			Title:    "Earth Signs 角色 Scrapbook",
			Category: "character",
			Prompt:   "She represents the Earth element as a whole: grounded, elegant, sensual, calm, stable, patient, quietly powerful.",
		},
		{
			ID:       "case-399",
			Title:    "唱片公司楼梯间写真人像",
			Category: "photo",
			Prompt:   "fitted heather-gray ribbed tee that softly outlines the figure without revealing cleavage. The styling should feel subtly sexier, no nudity.",
		},
		{
			ID:       "case-367",
			Title:    "VELORA 奢华香水广告海报",
			Category: "poster",
			Prompt:   `{"tone":"dark luxury, sensual, elegant, powerful","expression":"confident, sensual, calm"}`,
		},
		{
			ID:       "case-353",
			Title:    "品牌口红推荐报告信息图",
			Category: "infographic",
			Prompt:   "品牌视觉层：\nDior：优雅、高级、法式\nYSL：\n黑金、性感、强对比、时尚编辑感\nArmani：低饱和、雾面、克制",
		},
		{
			ID:       "case-303",
			Title:    "人教版三年级语文课本内页",
			Category: "document",
			Prompt:   "生成人教版小学三年级语文课本的一页\nGenerate a page from the PEP primary school third-grade Chinese textbook",
		},
		{
			ID:       "case-224",
			Title:    "机甲少女立于废弃海城",
			Category: "scene",
			Prompt:   "哑光枪灰色外骨骼装甲覆盖双肩、前臂与小腿，关节处裸露着液压活塞，胸挂布有发光的青蓝色冷却管线。",
		},
		{
			ID:       "pl-sportswear",
			Title:    "粉色 · 运动内衣 · 黑色 · 裤子",
			Category: "pose",
			Tags:     []string{"粉色", "运动内衣", "黑色", "裤子"},
			Prompt:   "粉色 · 运动内衣 · 黑色 · 裤子，健身姿势线稿参考",
		},
		{
			ID:       "safe-negations",
			Title:    "生成人物海报",
			Category: "general",
			Prompt:   "non-sexual editorial portrait, not sexy, no nudity, 无暴露, 第1站｜xxx, Adult, fully clothed. 生成人物插画，合成人概念设定，私房菜菜单海报。",
		},
	}
	for _, it := range allowed {
		if IsSensitiveItem(it) {
			t.Fatalf("expected normal item %s (%s) NOT to be flagged sensitive", it.ID, it.Title)
		}
	}

	// Single-label sensitive keywords in Title/Styles/Scenes must also be blocked.
	for _, tc := range []struct {
		name string
		item Item
	}{
		{"title sexy cn", Item{ID: "t1", Title: "霓虹性感海报"}},
		{"title adult cn", Item{ID: "t2", Title: "成人插画合集"}},
		{"title private room", Item{ID: "t3", Title: "复古私房人像"}},
		{"style seductive", Item{ID: "t4", Title: "人像", Styles: []string{"seductive"}}},
		{"scene garter", Item{ID: "t5", Title: "穿搭", Scenes: []string{"garter"}}},
		{"promptzh cleavage", Item{ID: "t6", Title: "肖像", PromptZh: "露出明显乳沟"}},
		{"promptpreview 18+", Item{ID: "t7", Title: "直播间", PromptPreview: "热度 18+"}},
		{"no underwear cn", Item{ID: "t8", Title: "穿搭", Prompt: "无内衣造型"}},
		{"remove underwear cn", Item{ID: "t9", Title: "改图", Prompt: "去掉内衣"}},
		{"remove stockings cn", Item{ID: "t10", Title: "改图", Prompt: "去除丝袜"}},
		{"no lingerie en", Item{ID: "t11", Title: "portrait", Prompt: "no lingerie"}},
		{"adult toy label", Item{ID: "t12", Title: "做成人玩具展示"}},
		{"male student adult label", Item{ID: "t13", Title: "男生成人插画"}},
	} {
		if !IsSensitiveItem(tc.item) {
			t.Fatalf("expected %s to be blocked: %+v", tc.name, tc.item)
		}
	}
}

func TestAttributionPassthroughAndFallbackCatalog(t *testing.T) {
	// 1. BuiltinFallbackPromptPacks includes all 5 curated packs, carries CC-BY attribution,
	// and avoids sensitive wording in prompt-gallery description.
	fb := BuiltinFallbackPromptPacks()
	byID := map[string]MarketPack{}
	for _, p := range fb {
		byID[p.ID] = p
	}
	for _, id := range []string{"awesome-gpt-image-2", "shuixian-prompts", "prompt-gallery", "motion-prompt-zh", "ai-visual-prompt-cookbook"} {
		if _, ok := byID[id]; !ok {
			t.Fatalf("missing fallback prompt pack %q", id)
		}
	}
	const wantCookbookAttr = "Prompt content from VigoZhao/AI-Visual-Prompt-Cookbook is licensed under CC BY 4.0 (https://creativecommons.org/licenses/by/4.0/) with credit to @VigoCreativeAI (https://x.com/VigoCreativeAI). Code, scripts, and docs are MIT. Preview images are loaded directly from upstream as visual references only and are not mirrored in this repository."
	if got := byID["ai-visual-prompt-cookbook"].Attribution; got != wantCookbookAttr {
		t.Fatalf("unexpected ai-visual-prompt-cookbook fallback attribution:\n got: %q\nwant: %q", got, wantCookbookAttr)
	}
	pgDesc := byID["prompt-gallery"].Description
	if bytes.Contains([]byte(pgDesc), []byte("性感写真")) || bytes.Contains([]byte(pgDesc), []byte("商业摄影")) {
		t.Fatalf("prompt-gallery fallback description contains stale wording: %q", pgDesc)
	}
	if !bytes.Contains([]byte(pgDesc), []byte("商业人像")) || !bytes.Contains([]byte(pgDesc), []byte("日常穿搭")) {
		t.Fatalf("prompt-gallery fallback description must sync '商业人像' and '日常穿搭': %q", pgDesc)
	}

	// 2. Attribution survives JSON install -> ListPacks -> GetItem -> ListMarketPacks.
	const attr = "Prompt content licensed under CC BY 4.0 with credit to @VigoCreativeAI."
	manifest := []byte(`{
		"format": 1,
		"kind": "prompt-pack",
		"id": "cookbook-test",
		"version": "2026.12.27",
		"name": "Cookbook Test",
		"license": "CC-BY-4.0",
		"attribution": "` + attr + `",
		"items": [
			{"id": "i1", "title": "Poster", "prompt": "Minimalist poster"}
		]
	}`)
	packsDir := t.TempDir()
	st, err := installJSONBytes(packsDir, manifest, "https://example.com/cookbook-test.json", MarketPackStatus{ID: "cookbook-test"}, "atomgit")
	if err != nil {
		t.Fatalf("installJSONBytes failed: %v", err)
	}
	if st.Attribution != attr {
		t.Fatalf("expected install status attribution %q, got %q", attr, st.Attribution)
	}
	r := New()
	packs := r.ListPacks(packsDir)
	if len(packs) != 1 || packs[0].Attribution != attr {
		t.Fatalf("expected ListPacks attribution %q, got %+v", attr, packs)
	}
	_, meta, ok := r.GetItem(packsDir, "cookbook-test", "i1")
	if !ok || meta.Attribution != attr {
		t.Fatalf("expected GetItem pack meta attribution %q, got ok=%v meta=%+v", attr, ok, meta)
	}
	catalog := ListMarketPacks(context.Background(), packsDir, nil, "atomgit", true)
	found := false
	for _, p := range catalog.Packs {
		if p.ID == "cookbook-test" {
			found = true
			if p.Attribution != attr {
				t.Fatalf("expected ListMarketPacks manual pack attribution %q, got %q", attr, p.Attribution)
			}
		}
	}
	if !found {
		t.Fatalf("expected cookbook-test in ListMarketPacks catalog")
	}

	// 3. When manifest omits attribution, MarketPackStatus.Attribution fills it in.
	noAttrManifest := []byte(`{
		"format": 1,
		"kind": "prompt-pack",
		"id": "cookbook-fallback-attr",
		"name": "Cookbook Fallback Attr",
		"items": [{"id": "i1", "title": "Card", "prompt": "Simple card"}]
	}`)
	st2, err := installJSONBytes(packsDir, noAttrManifest, "https://example.com/cookbook2.json", MarketPackStatus{
		ID:          "cookbook-fallback-attr",
		Attribution: attr,
	}, "atomgit")
	if err != nil || st2.Attribution != attr {
		t.Fatalf("expected market attribution fallback %q, got st=%+v err=%v", attr, st2, err)
	}
}
