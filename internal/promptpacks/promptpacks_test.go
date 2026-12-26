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
	st, err := InstallFromURL(context.Background(), packsDir, srv.URL+"/demo-prompts.json", "", "gitee")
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
	if reg.Items[1].Category != "sexy" || reg.Items[1].CategoryName != "性感写真" {
		t.Fatalf("expected sexy category item retained, got %+v", reg.Items[1])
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
	thumbURLs := buildCandidateImageURLs(e, reg.Items[0], true, "gitee")
	if len(thumbURLs) == 0 || thumbURLs[0] != "https://cdn.jsdelivr.net/gh/lukaizj/prompt-gallery@main/images/thumbs/13510.webp" {
		t.Fatalf("expected thumb URL resolved from ImageBaseURL fallback, got %+v", thumbURLs)
	}
	fullURLs := buildCandidateImageURLs(e, reg.Items[0], false, "gitee")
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
