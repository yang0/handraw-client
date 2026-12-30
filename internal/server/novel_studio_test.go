package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func TestNovelStudioFullLifecycle(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	call := func(method, ep string, payload any) map[string]any {
		t.Helper()
		rr := doReq(t, h, srv.Token, method, ep, payload)
		if rr.Code != 200 {
			t.Fatalf("%s %s -> %d: %s", method, ep, rr.Code, rr.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", ep, err)
		}
		return out
	}

	// 1. Create standalone project in custom user directory + auto AssetKit
	parentDir := t.TempDir()
	created := call("POST", "/api/novel-studio/projects/create", map[string]any{
		"dir":            parentDir,
		"createSubdir":   true,
		"title":          "凡人修仙传",
		"createAssetKit": true,
		"defaultStyleId": "FH-031",
	})
	projDir := asString(created["dir"])
	manifest := created["manifest"].(map[string]any)
	kitID := asString(manifest["assetKitId"])
	if projDir == "" || kitID == "" {
		t.Fatalf("expected projDir and kitID, got %+v", created)
	}

	// Verify reverse link on GET /api/asset-kits/{id}
	kitRes := call("GET", "/api/asset-kits/"+kitID, nil)
	kitObj := kitRes["kit"].(map[string]any)
	if !sameVaultPath(asString(kitObj["linkedNovelStudioDir"]), projDir) {
		t.Fatalf("expected linkedNovelStudioDir=%s, got %+v", projDir, kitObj["linkedNovelStudioDir"])
	}

	// 2. Import multi-volume novel (人界篇 + 灵界篇)
	p := strings.Repeat("青翠山峦间云雾缭绕，少年韩立背着药篓走上石阶。", 14)
	novelText := "第一卷 人界篇\n\n第1章 山边小村\n" + p + "\n\n第2章 七玄门\n" + p + "\n\n第二卷 灵界篇\n\n第3章 空间节点\n" + p + "\n\n第4章 天渊城\n" + p
	prev := call("POST", "/api/article/novel/preview-split", map[string]any{
		"title": "凡人修仙传",
		"text":  novelText,
	})
	imp := call("POST", "/api/novel-studio/import/commit", map[string]any{
		"dir":       projDir,
		"previewId": asString(prev["previewId"]),
		"title":     "凡人修仙传",
	})
	if int(imp["volumeCount"].(float64)) != 2 || int(imp["totalImported"].(float64)) != 4 {
		t.Fatalf("expected 2 volumes / 4 chapters, got %+v", imp)
	}

	// 3. Create 90-chapter indexed volume and stream-read without extracting
	var big strings.Builder
	bp := strings.Repeat("仙界灵气翻涌，星辰坠落如雨，法则之力震荡九霄。", 16)
	for i := 1; i <= 90; i++ {
		fmt.Fprintf(&big, "第%d章 渡劫%d\n%s\n\n", i, i, bp)
	}
	prevBig := call("POST", "/api/article/novel/preview-split", map[string]any{
		"title": "仙界篇",
		"text":  big.String(),
	})
	_ = call("POST", "/api/novel-studio/import/commit", map[string]any{
		"dir":              projDir,
		"previewId":        asString(prevBig["previewId"]),
		"targetVolumeName": "仙界篇",
	})
	tree := call("GET", "/api/novel-studio/tree?dir="+urlQueryEscape(projDir), nil)
	vols := tree["volumes"].([]any)
	if len(vols) != 3 {
		t.Fatalf("expected 3 volumes, got %d", len(vols))
	}
	vol3 := vols[2].(map[string]any)
	if vol3["hasSourceIndex"] != true {
		t.Fatalf("expected 3rd volume to be indexed, got %+v", vol3["mode"])
	}
	v3Chs := vol3["chapters"].([]any)
	seg50Key := asString(v3Chs[49].(map[string]any)["key"])
	read50 := call("GET", "/api/novel-studio/chapter/read?dir="+urlQueryEscape(projDir)+"&key="+urlQueryEscape(seg50Key), nil)
	if read50["materialized"] != false || !strings.Contains(asString(read50["original"]), "仙界灵气翻涌") {
		t.Fatalf("expected direct stream read of unextracted chapter 50, got %+v", read50)
	}

	// Unlock-edit original chapter 50 -> materializes .md
	savedOrig := call("PUT", "/api/novel-studio/chapter/original", map[string]any{
		"dir":     projDir,
		"key":     seg50Key,
		"title":   "第50章 渡劫50",
		"content": "修订后的第50章正文。",
	})
	if asString(savedOrig["originalPath"]) == "" {
		t.Fatalf("expected materialized originalPath, got %+v", savedOrig)
	}

	// 4. Create adaptation, save chapter 1, create N:1 bundle of ch1+ch2, verify concatenated read
	vol1 := vols[0].(map[string]any)
	v1Chs := vol1["chapters"].([]any)
	ch1Key := asString(v1Chs[0].(map[string]any)["key"])
	ch2Key := asString(v1Chs[1].(map[string]any)["key"])

	_ = call("POST", "/api/novel-studio/adaptations/create", map[string]any{
		"dir":  projDir,
		"name": "第一人称爽文版",
	})
	bundle := call("POST", "/api/novel-studio/adaptations/bundle", map[string]any{
		"dir":        projDir,
		"adaptation": "第一人称爽文版",
		"title":      "第01集 少年入宗",
		"sourceKeys": []string{ch1Key, ch2Key},
	})
	bPath := asString(bundle["adaptationPath"])
	_ = call("PUT", "/api/novel-studio/chapter/adaptation", map[string]any{
		"dir":            projDir,
		"adaptation":     "第一人称爽文版",
		"adaptationPath": bPath,
		"sourceKey":      ch1Key,
		"sourceChapters": []string{ch1Key, ch2Key},
		"title":          "第01集 少年入宗",
		"content":        "我叫韩立，那年我十岁，踏上了七玄门的石阶。",
		"handoffSummary": "韩立通过七玄门考核。",
	})
	readBundle := call("GET", "/api/novel-studio/chapter/read?dir="+urlQueryEscape(projDir)+"&adaptation="+urlQueryEscape("第一人称爽文版")+"&adaptationPath="+urlQueryEscape(bPath), nil)
	if !strings.Contains(asString(readBundle["original"]), "第1章 山边小村") || !strings.Contains(asString(readBundle["original"]), "第2章 七玄门") {
		t.Fatalf("expected concatenated originals for N:1 bundle, got: %s", asString(readBundle["original"]))
	}

	// Sync canvas status back to adaptation frontmatter
	_ = call("POST", "/api/novel-studio/chapter/sync-status", map[string]any{
		"dir":            projDir,
		"adaptation":     "第一人称爽文版",
		"adaptationPath": bPath,
		"status":         "done",
		"canvasId":       "cvs_ep1",
		"doneImages":     6,
	})
	// An older canvas must not reclaim an adaptation or reset its completed pages.
	stale := call("POST", "/api/novel-studio/chapter/sync-status", map[string]any{
		"dir": projDir, "adaptation": "第一人称爽文版", "adaptationPath": bPath,
		"canvasId": "old", "expectedCanvasId": "old", "doneImages": 0, "status": "planned",
	})
	if stale["ok"] != false {
		t.Fatal("stale canvas changed the chapter binding")
	}
	rawAd, _ := os.ReadFile(filepath.Join(projDir, novelStudioAdaptationsDir, "第一人称爽文版", filepath.FromSlash(bPath)))
	adMeta, _, _ := parseSimpleYAMLFrontmatter(string(rawAd))
	if adMeta["status"] != "done" || adMeta["canvasId"] != "cvs_ep1" || adMeta["doneImages"] != "6" {
		t.Fatalf("unexpected adaptation frontmatter after sync: %+v", adMeta)
	}

	// 5. Apply scanned assets into AssetKit (core+arc applied, ephemeral skipped, alias/look merged)
	apply1 := call("POST", "/api/novel-studio/assets/scan/apply", map[string]any{
		"dir": projDir,
		"characters": []map[string]any{
			{"name": "韩立", "aliases": []string{"韩师弟"}, "scope": "core", "appearance": "黑瘦少年，粗布短打", "selected": true},
			{"name": "墨大夫", "scope": "arc", "appearance": "清瘦老者，灰袍长须", "selected": true},
			{"name": "路人甲", "scope": "ephemeral", "appearance": "普通村民", "selected": false},
		},
		"props":  []map[string]any{{"name": "掌天瓶", "scope": "core", "description": "墨绿色小瓶", "selected": true}},
		"scenes": []map[string]any{{"name": "神手谷", "scope": "arc", "description": "幽静山谷竹屋", "selected": true}},
	})
	if int(apply1["addedChars"].(float64)) != 2 || int(apply1["addedProps"].(float64)) != 1 || int(apply1["addedScenes"].(float64)) != 1 {
		t.Fatalf("unexpected apply1: %+v", apply1)
	}
	// Second apply referencing alias "韩师弟" should merge instead of duplicate
	apply2 := call("POST", "/api/novel-studio/assets/scan/apply", map[string]any{
		"dir": projDir,
		"characters": []map[string]any{
			{
				"name":         "韩师弟",
				"aliases":      []string{"厉飞雨"},
				"scope":        "core",
				"baseFeatures": "皮肤黝黑、相貌平平、眼神沉稳内敛",
				"appearance":   "皮肤黝黑、相貌平平的沉稳青年，青衫长袍",
				"looks":        []map[string]any{{"label": "筑基青衫装", "periodTag": "筑基期·宗门日常", "appearance": "青色道袍，腰悬灵兽袋"}},
				"selected":     true,
			},
		},
	})
	if int(apply2["mergedChars"].(float64)) != 1 || int(apply2["addedChars"].(float64)) != 0 {
		t.Fatalf("expected alias merge without duplicate, got %+v", apply2)
	}
	// Apply creature + global eraSpec/worldSetting and verify sync to AssetKit
	apply3 := call("POST", "/api/novel-studio/assets/scan/apply", map[string]any{
		"dir":          projDir,
		"genre":        "古代修仙",
		"eraSpec":      "中国古代架空东方修仙界（参考唐宋）：交领宽袖道袍与短打、青砖飞檐、木石车驾，禁现代服饰与电子产品",
		"worldSetting": "灵气氤氲、荒漠与仙城并存的东方古风修仙世界，色调沉稳厚重",
		"characters": []map[string]any{
			{
				"name":       "沙虫兽",
				"entityKind": "creature",
				"roleTag":    "妖兽",
				"scope":      "arc",
				"appearance": "东方仙侠古风沙漠妖兽，体长数丈，土黄色厚重分节甲壳，无目圆口密布倒钩利齿",
				"selected":   true,
			},
		},
	})
	if int(apply3["addedChars"].(float64)) != 1 {
		t.Fatalf("expected creature addedChars=1, got %+v", apply3)
	}
	kitAfter := call("GET", "/api/asset-kits/"+kitID, nil)["kit"].(map[string]any)
	if !strings.Contains(asString(kitAfter["eraSpec"]), "东方修仙界") {
		t.Fatalf("expected eraSpec synced to AssetKit, got %q", asString(kitAfter["eraSpec"]))
	}
	// Verify baseFeatures, periodTag, and default lockBaseRef=true on merged look
	foundLook := false
	for _, rawC := range kitAfter["characters"].([]any) {
		cm := rawC.(map[string]any)
		if asString(cm["name"]) == "韩立" {
			if !strings.Contains(asString(cm["baseFeatures"]), "皮肤黝黑") {
				t.Fatalf("expected baseFeatures synced on 韩立, got %q", asString(cm["baseFeatures"]))
			}
			for _, rawL := range cm["looks"].([]any) {
				lm := rawL.(map[string]any)
				if asString(lm["label"]) == "筑基青衫装" {
					foundLook = true
					if asString(lm["periodTag"]) != "筑基期·宗门日常" || lm["lockBaseRef"] != true {
						t.Fatalf("unexpected merged look metadata: %+v", lm)
					}
				}
			}
		}
	}
	if !foundLook {
		t.Fatalf("expected 筑基青衫装 look on 韩立")
	}
}

func TestNovelStudioPromoScriptRewriteFormat(t *testing.T) {
	sk := getNovelRewriteSkill("first_person_hook")
	if sk.ID != "first_person_hook" || sk.DefaultFormat != "promo_script" {
		t.Fatalf("unexpected first_person_hook skill: %+v", sk)
	}
	// Legacy motion_comic maps cleanly to first_person_hook / promo_script
	if legacy := getNovelRewriteSkill("motion_comic"); legacy.ID != "first_person_hook" {
		t.Fatalf("expected legacy motion_comic -> first_person_hook, got %q", legacy.ID)
	}
	if eff := resolveEffectiveRewriteFormat("motion_comic", false, sk); eff != "promo_script" {
		t.Fatalf("expected legacy motion_comic format -> promo_script, got %q", eff)
	}
	// Stale non-manual format ("prose" saved before promo_script existed) follows preset default
	if eff := resolveEffectiveRewriteFormat("prose", false, sk); eff != "promo_script" {
		t.Fatalf("expected stale non-manual prose -> promo_script, got %q", eff)
	}
	// Explicit manual override is honored
	if eff := resolveEffectiveRewriteFormat("prose", true, sk); eff != "prose" {
		t.Fatalf("expected manual prose override to stay prose, got %q", eff)
	}
	inst := novelRewriteFormatInstructions("promo_script")
	for _, want := range []string{"裸声连贯", "场景：", "[画面]", "不要写景别", "无主肢体", "40–80 字", "[旁白]", "我；", "[SFX]", "我：台词", "顶格开头", "随身物品", "对话回合完整", "对白起头铁律", "严禁内心 OS", "第一人称有声故事", "换时空/换回忆/跨日必起新场", "说话人零串台", "## 场2", "只列本场实际露面或出声的角色", "不需要再重复写人物造型", "闪回"} {
		if !strings.Contains(inst, want) {
			t.Fatalf("expected %q in promo_script instructions", want)
		}
	}
	if !strings.Contains(sk.Prompt, "裸声连贯") || !strings.Contains(sk.Prompt, "克制冷补刀") || !strings.Contains(sk.Prompt, "严禁使用 `[VO]`") || !strings.Contains(sk.Prompt, "另起一个新场") {
		t.Fatalf("expected updated viral-story rules in first_person_hook prompt")
	}
	// Round-trip recipe save/load
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, "02-改写稿", "漫画推文版"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec := NovelAdaptationRecipe{Name: "漫画推文版", Preset: "first_person_hook", Format: "promo_script", TargetRunes: 1800}
	if err := saveAdaptationRecipe(proj, "漫画推文版", rec); err != nil {
		t.Fatalf("saveAdaptationRecipe: %v", err)
	}
	loaded := loadAdaptationRecipe(proj, "漫画推文版")
	if loaded.Preset != "first_person_hook" || loaded.Format != "promo_script" {
		t.Fatalf("unexpected loaded recipe: %+v", loaded)
	}
}

func TestNovelStudioFastScanHelpers(t *testing.T) {
	// 1. computeScanWindows groups up to 4 chapters or <= 18,000 runes
	chs := make([]NovelStudioChapterNode, 9)
	for i := range chs {
		chs[i] = NovelStudioChapterNode{Key: fmt.Sprintf("k%d", i+1), Title: fmt.Sprintf("第%d章", i+1), RuneCount: 3000}
	}
	wins := computeScanWindows(chs)
	if len(wins) != 3 || len(wins[0]) != 4 || len(wins[1]) != 4 || len(wins[2]) != 1 {
		t.Fatalf("unexpected window split for 9x3000: %d", len(wins))
	}
	// Large chapter forces earlier split
	big := []NovelStudioChapterNode{
		{Key: "a", RuneCount: 12000},
		{Key: "b", RuneCount: 10000},
	}
	if bw := computeScanWindows(big); len(bw) != 2 {
		t.Fatalf("expected 2 windows for 12k+10k, got %d", len(bw))
	}
	// 2. Cache key determinism & invalidation
	in1 := []scanChapterInput{{Key: "a", Title: "A", Text: "韩立走出山洞。"}}
	in2 := []scanChapterInput{{Key: "a", Title: "A", Text: "韩立走出山洞！"}}
	k1 := buildScanWindowCacheKey("adaptation_first", "", in1)
	k1b := buildScanWindowCacheKey("adaptation_first", "", in1)
	k2 := buildScanWindowCacheKey("adaptation_first", "", in2)
	k3 := buildScanWindowCacheKey("original_only", "", in1)
	if k1 == "" || k1 != k1b || k1 == k2 || k1 == k3 {
		t.Fatalf("unexpected cache keys: %q %q %q %q", k1, k1b, k2, k3)
	}
	// 3. Cache round-trip
	dir := t.TempDir()
	saveNovelScanCache(dir, map[string]scanExtractWindowResult{
		k1: {Characters: []scanExtractEntity{{Name: "韩立", Scope: "core", Clues: "青衫青年"}}},
	})
	loaded := loadNovelScanCache(dir)
	if len(loaded[k1].Characters) != 1 || loaded[k1].Characters[0].Name != "韩立" {
		t.Fatalf("unexpected loaded cache: %+v", loaded)
	}
	// 4. Scan responses tolerate common JSON-mode relay defects instead of
	// surfacing the raw "unexpected end of JSON input" parser error.
	var parsed scanExtractWindowResult
	if err := unmarshalAssetScanJSON("```json\n{\"characters\":[{\"name\":\"韩立\",}],}\n```", &parsed); err != nil || len(parsed.Characters) != 1 || parsed.Characters[0].Name != "韩立" {
		t.Fatalf("expected repaired scan JSON, err=%v parsed=%+v", err, parsed)
	}
	if err := unmarshalAssetScanJSON("", &parsed); err == nil || !strings.Contains(err.Error(), "未返回有效的盘点 JSON") {
		t.Fatalf("expected readable empty scan response error, got %v", err)
	}
}

func TestNovelStudioDesignBatchMatching(t *testing.T) {
	c1 := &scannedAssetCharacter{ID: "sc_1", Name: "林遥", EntityKind: "character", Appearance: "青衫", Looks: []scannedAssetLook{{Label: "执事常服", Appearance: "青衫"}}}
	c2 := &scannedAssetCharacter{ID: "sc_2", Name: "沙原巨狼", EntityKind: "creature", Appearance: "青毛独角"}
	c3 := &scannedAssetCharacter{ID: "sc_3", Name: "铁甲百夫长", EntityKind: "character", Appearance: "铁甲、络腮胡"}
	batch := []designCharInput{
		{ID: "sc_1", Name: "林遥", EntityKind: "character"},
		{ID: "sc_2", Name: "沙原巨狼", EntityKind: "creature"},
		{ID: "sc_3", Name: "铁甲百夫长", EntityKind: "character"},
	}
	charByID := map[string]*scannedAssetCharacter{"sc_1": c1, "sc_2": c2, "sc_3": c3}
	designed := map[string]bool{}

	out := &designBatchOutput{
		Characters: []designCharOut{
			{ID: "sc_1", Name: "林遥", BaseFeatures: "面容清瘦、肤色偏白、眉眼沉静", Appearance: "中国古代玄幻背景的青年旅人，二十余岁，束发配素布发带，身着洗旧青灰粗布长衫与深色布靴，体态挺拔。", Looks: []struct {
				Label       string `json:"label"`
				PeriodTag   string `json:"periodTag,omitempty"`
				Age         string `json:"age,omitempty"`
				BaseAge     string `json:"baseAge,omitempty"`
				Identity    string `json:"identity,omitempty"`
				OutfitScene string `json:"outfitScene,omitempty"`
				Appearance  string `json:"appearance"`
			}{{Label: "执事常服", Identity: "宗门执事", OutfitScene: "白日宗门内务", Appearance: "青灰窄袖长衫，乌木腰牌与深色皮靴。"}}},
		},
		// Model splits creature into "creatures" and alters the ID; should still match by Name.
		Creatures: []designCharOut{
			{ID: "wrong_id", Name: "沙原巨狼", BaseFeatures: "额生乌黑独角、青灰短毛、碧绿竖瞳", Appearance: "中国古代荒原题材的单只巨狼，肩高约半丈，身覆青灰短毛与硬质鬃脊，额心生乌黑独角，四肢粗壮配暗色利爪。"},
		},
	}
	applyDesignBatchResult(out, batch, nil, nil, charByID, nil, nil, designed)

	if !designed["sc_1"] || !designed["sc_2"] {
		t.Fatalf("expected sc_1 and sc_2 to be marked designed, got %+v", designed)
	}
	if designed["sc_3"] {
		t.Fatalf("expected omitted sc_3 to remain undesigned for recovery pass")
	}
	if c2.BaseFeatures == "" || c2.Appearance == "青毛独角" {
		t.Fatalf("expected creature split-key + name fallback to update c2, got %+v", c2)
	}
	if c1.Looks[0].Identity != "宗门执事" || c1.Looks[0].OutfitScene != "白日宗门内务" {
		t.Fatalf("expected structured look fields to propagate, got %+v", c1.Looks[0])
	}
}

func TestNovelStudioCastRosterPruningAndHandoff(t *testing.T) {
	chars := []NovelCharacter{
		{Name: "林遥", Scope: "core", Aliases: []string{"林师兄"}, Appearance: "青衫青年"},
		{Name: "沈青", Scope: "arc", Aliases: []string{"沈掌柜"}, Appearance: "灰袍老者"},
		{Name: "无关路人", Scope: "arc", Aliases: []string{"远方甲"}, Appearance: "黑衣"},
	}
	pruned := buildCastRosterPromptForText(chars, "夜色降临，沈掌柜推开木门，将木盒递给年轻人。")
	if !strings.Contains(pruned, "林遥") {
		t.Fatalf("expected core anchor 林遥 to be retained, got %q", pruned)
	}
	if !strings.Contains(pruned, "沈青") {
		t.Fatalf("expected alias-matched 沈青 to be retained, got %q", pruned)
	}
	if strings.Contains(pruned, "无关路人") {
		t.Fatalf("expected unmentioned 无关路人 to be pruned, got %q", pruned)
	}

	outline := map[string]NovelOutlineEntry{
		"k1": {Summary: "林遥初入荒城，与沈掌柜定下交易。"},
	}
	h := makeChapterTailHandoff(outline, "k1", strings.Repeat("风沙呼啸。", 80)+"城门缓缓合拢。")
	if !strings.Contains(h, "上章梗概：") || !strings.Contains(h, "城门缓缓合拢。") {
		t.Fatalf("unexpected tail handoff: %q", h)
	}
}

func TestNovelStudioChaptersMatchAssets(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	call := func(method, ep string, payload any) map[string]any {
		t.Helper()
		rr := doReq(t, h, srv.Token, method, ep, payload)
		if rr.Code != 200 {
			t.Fatalf("%s %s -> %d: %s", method, ep, rr.Code, rr.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", ep, err)
		}
		return out
	}

	parentDir := t.TempDir()
	created := call("POST", "/api/novel-studio/projects/create", map[string]any{
		"dir":            parentDir,
		"createSubdir":   true,
		"title":          "青原风物志",
		"createAssetKit": true,
	})
	projDir := asString(created["dir"])

	// Import 2 chapters into the standalone project.
	ch1Body := strings.Repeat("林遥背着竹篓踏入青云观山门，门前石阶刻着玄铁古剑纹样。", 10)
	ch2Body := strings.Repeat("沈掌柜在青石街酒肆摊开青铜铜镜，只见镜面泛起微光。", 10)
	prev := call("POST", "/api/article/novel/preview-split", map[string]any{
		"title": "青原风物志",
		"text":  "第一章 初入山门\n" + ch1Body + "\n\n第二章 夜市奇遇\n" + ch2Body,
	})
	_ = call("POST", "/api/novel-studio/import/commit", map[string]any{
		"dir":       projDir,
		"previewId": asString(prev["previewId"]),
		"title":     "青原风物志",
	})
	tree := call("GET", "/api/novel-studio/tree?dir="+urlQueryEscape(projDir), nil)
	vols, _ := tree["volumes"].([]any)
	chs, _ := vols[0].(map[string]any)["chapters"].([]any)
	k1 := asString(chs[0].(map[string]any)["key"])
	k2 := asString(chs[1].(map[string]any)["key"])

	// Save scan report covering both chapters (k1 has 林遥 / 玄铁古剑 / 青云观; k2 has 沈掌柜 / 青铜铜镜 / 青石街酒肆)
	saveNovelLastScan(projDir, &novelAssetScanReport{
		ProjectDir: projDir,
		Characters: []scannedAssetCharacter{
			{ID: "sc_1", Name: "林遥", Scope: "core", ChapterKeys: []string{k1}, Selected: true},
			{ID: "sc_2", Name: "沈青", Aliases: []string{"沈掌柜"}, Scope: "arc", Selected: true}, // legacy item without ChapterKeys -> matched via alias in text!
		},
		Props: []scannedAssetSimple{
			{ID: "sp_1", Name: "玄铁古剑", Scope: "arc", ChapterKeys: []string{k1}, Selected: true},
			{ID: "sp_2", Name: "青铜铜镜", Scope: "arc", Selected: true},
		},
		Scenes: []scannedAssetSimple{
			{ID: "ss_1", Name: "青云观", Scope: "arc", ChapterKeys: []string{k1}, Selected: true},
			{ID: "ss_2", Name: "青石街酒肆", Scope: "arc", Selected: true},
		},
	})

	// Apply all scanned items into linked AssetKit (syncs ChapterKeys as well).
	rep := loadNovelLastScan(projDir)
	applyRes := call("POST", "/api/novel-studio/assets/scan/apply", map[string]any{
		"dir":        projDir,
		"characters": rep.Characters,
		"props":      rep.Props,
		"scenes":     rep.Scenes,
	})
	kitID := asString(applyRes["assetKitId"])

	// Filter by Chapter 2 only: should match 沈青 (via alias 沈掌柜 in k2), 青铜铜镜, 青石街酒肆 — NOT 林遥 / 玄铁古剑 / 青云观!
	m2 := call("POST", "/api/novel-studio/chapters/match-assets", map[string]any{
		"dir":         projDir,
		"assetKitId":  kitID,
		"chapterKeys": []string{k2},
	})
	scanM := m2["scan"].(map[string]any)
	kitM := m2["kit"].(map[string]any)
	if len(scanM["charIds"].([]any)) != 1 || scanM["charIds"].([]any)[0] != "sc_2" {
		t.Fatalf("expected only sc_2 for chapter 2, got %v", scanM["charIds"])
	}
	if len(scanM["propIds"].([]any)) != 1 || scanM["propIds"].([]any)[0] != "sp_2" {
		t.Fatalf("expected only sp_2 for chapter 2, got %v", scanM["propIds"])
	}
	if len(kitM["charIds"].([]any)) != 1 || len(kitM["sceneIds"].([]any)) != 1 {
		t.Fatalf("expected 1 char and 1 scene in kit match for chapter 2, got %+v", kitM)
	}

	// Filter by both chapters: should match everything (2 chars, 2 props, 2 scenes)
	mBoth := call("POST", "/api/novel-studio/chapters/match-assets", map[string]any{
		"dir":         projDir,
		"assetKitId":  kitID,
		"chapterKeys": []string{k1, k2},
	})
	scanBoth := mBoth["scan"].(map[string]any)
	if len(scanBoth["charIds"].([]any)) != 2 || len(scanBoth["propIds"].([]any)) != 2 || len(scanBoth["sceneIds"].([]any)) != 2 {
		t.Fatalf("expected all 2+2+2 assets across k1+k2, got %+v", scanBoth)
	}
}

func TestNovelStudioFourFormatsPersistenceAndPrompt(t *testing.T) {
	if def := defaultNovelStudioRecipe("默认"); def.Preset != "comic_drama" {
		t.Fatalf("expected default preset comic_drama, got %q", def.Preset)
	}

	// Verify enriched format prompts across all 4 formats.
	if inst := novelRewriteFormatInstructions("script_md"); !strings.Contains(inst, "场景：") || !strings.Contains(inst, "衣着") {
		t.Fatalf("expected script_md prompt enrichment, got: %s", inst)
	}
	if inst := novelRewriteFormatInstructions("script_triangle"); !strings.Contains(inst, "△") || !strings.Contains(inst, "▲") || !strings.Contains(inst, "衣着") {
		t.Fatalf("expected script_triangle prompt enrichment, got: %s", inst)
	}
	if inst := novelRewriteFormatInstructions("prose"); !strings.Contains(inst, "说话人") || !strings.Contains(inst, "衣着") {
		t.Fatalf("expected prose prompt enrichment, got: %s", inst)
	}

	// Verify format-aware ending tail skips headers/metadata for script_md, script_triangle and prose.
	mdBody := "# 【五点整的回执】\n## 场1 内 · 社区服务台 · 傍晚\n人物：林遥（浅杏针织衫）、办事员\n场景：夕阳斜照。\n\n林遥拍下回执。\n\n办事员：系统里没你的记录。\n\n林遥：那就把收件记录打出来！"
	if tail := scriptStoryTail(mdBody, "script_md"); !strings.Contains(tail, "收件记录打出来") || strings.Contains(tail, "## 场1") {
		t.Fatalf("unexpected script_md tail: %q", tail)
	}
	triBody := "1-1 傍晚 内 社区服务台\n人物：林遥、办事员\n△ 夕阳斜照。\n▲ 林遥拍回回执。\n林遥OS：这笔账该算清了。"
	if tail := scriptStoryTail(triBody, "script_triangle"); !strings.Contains(tail, "这笔账该算清了") || strings.Contains(tail, "1-1 傍晚") {
		t.Fatalf("unexpected script_triangle tail: %q", tail)
	}
	proseBody := "傍晚的社区服务中心人影稀疏。\n\n林遥把机打回执翻到背面，冷声问道：“五点整，谁替我撤的？”"
	if tail := scriptStoryTail(proseBody, "prose"); !strings.Contains(tail, "谁替我撤的") {
		t.Fatalf("unexpected prose tail: %q", tail)
	}

	// Verify legacy chapter detection when frontmatter lacks format.
	if got := resolveChapterAdaptationFormat("", mdBody, "prose"); got != "script_md" {
		t.Fatalf("expected script_md detection, got %q", got)
	}
	if got := resolveChapterAdaptationFormat("", triBody, "prose"); got != "script_triangle" {
		t.Fatalf("expected script_triangle detection, got %q", got)
	}
	if got := resolveChapterAdaptationFormat("", proseBody, "script_md"); got != "prose" {
		t.Fatalf("expected prose detection for plain text, got %q", got)
	}
	if got := resolveChapterAdaptationFormat("script_triangle", proseBody, "prose"); got != "script_triangle" {
		t.Fatalf("expected explicit frontmatter format to win, got %q", got)
	}

	// End-to-end single rewrite verifies Art Bible injection, expanded maxTok, frontmatter persistence & readback.
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	dir := t.TempDir()
	if err := saveNovelStudioManifest(dir, &NovelStudioManifest{
		Title:        "古风测试",
		Genre:        "古代武侠",
		EraSpec:      "唐宋江湖：交领劲装、夯土酒肆，禁现代服饰",
		WorldSetting: "暖黄灯笼与青灰石巷对比鲜明",
		NarrativePOV: "third_limited",
	}); err != nil {
		t.Fatal(err)
	}
	origDir := filepath.Join(dir, novelStudioOriginalsDir)
	if err := os.MkdirAll(origDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(origDir, "001.md"), []byte("雨夜里，林遥推开酒肆木门，把令牌拍在柜台上。"), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotSys string
	var gotMaxTok int
	model := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			MaxTokens int `json:"max_tokens"`
			Messages  []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		gotMaxTok = req.MaxTokens
		for _, m := range req.Messages {
			if m.Role == "system" {
				gotSys = m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]string{"role": "assistant", "content": triBody},
			}},
		})
	})

	h := srv.Handler()
	call := func(method, ep string, payload any) map[string]any {
		t.Helper()
		rr := doReq(t, h, srv.Token, method, ep, payload)
		if rr.Code != 200 {
			t.Fatalf("%s %s -> %d: %s", method, ep, rr.Code, rr.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", ep, err)
		}
		return out
	}

	rw := call("POST", "/api/novel-studio/rewrite/one", map[string]any{
		"dir":        dir,
		"adaptation": "片场版",
		"sourceKey":  "001.md",
		"modelRef":   model,
		"recipe": map[string]any{
			"preset":       "comic_drama",
			"format":       "script_triangle",
			"formatManual": true,
			"narrativePov": "third_person",
			"targetMode":   "fixed",
			"targetRunes":  2000,
		},
	})
	if asString(rw["adaptationFormat"]) != "script_triangle" {
		t.Fatalf("expected adaptationFormat=script_triangle, got %+v", rw["adaptationFormat"])
	}
	if !strings.Contains(gotSys, "唐宋江湖") || !strings.Contains(gotSys, "暖黄灯笼") {
		t.Fatalf("expected World/Era Art Bible injected into rewrite system prompt, got: %s", gotSys)
	}
	if gotMaxTok < 6000 {
		t.Fatalf("expected expanded max_tokens >= 6000 for 2000-rune script_triangle, got %d", gotMaxTok)
	}
	if !strings.Contains(asString(rw["handoffSummary"]), "这笔账该算清了") {
		t.Fatalf("expected ending-beat fallback handoffSummary, got %q", asString(rw["handoffSummary"]))
	}

	// Read back chapter and confirm format + POV persisted in frontmatter and exposed by API.
	read := call("GET", "/api/novel-studio/chapter/read?dir="+urlQueryEscape(dir)+"&adaptation="+urlQueryEscape("片场版")+"&key=001.md", nil)
	if asString(read["adaptationFormat"]) != "script_triangle" || asString(read["recipeNarrativePov"]) != "third_person" {
		t.Fatalf("unexpected chapter/read format/pov: format=%v pov=%v", read["adaptationFormat"], read["recipeNarrativePov"])
	}

	// Manual save without format preserves persisted frontmatter format.
	_ = call("PUT", "/api/novel-studio/chapter/adaptation", map[string]any{
		"dir":            dir,
		"adaptation":     "片场版",
		"adaptationPath": asString(rw["adaptationPath"]),
		"sourceKey":      "001.md",
		"title":          "001",
		"content":        triBody + "\n林遥：走吧。",
	})
	rawSaved, err := os.ReadFile(filepath.Join(dir, novelStudioAdaptationsDir, "片场版", filepath.FromSlash(asString(rw["adaptationPath"]))))
	if err != nil {
		t.Fatal(err)
	}
	meta, _, _ := parseSimpleYAMLFrontmatter(string(rawSaved))
	if meta["format"] != "script_triangle" || meta["narrativePov"] != "third_person" {
		t.Fatalf("expected manual save to preserve format/narrativePov frontmatter, got %+v", meta)
	}
}

func TestNovelStudioAutoDiscoversDefaultWorksProjects(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	// Create a valid novel project folder directly inside <worksDir>/小说项目 without registering it in settings.
	worksDir := settings.Get().WorksDir
	bookDir := filepath.Join(worksDir, "小说项目", "自动发现测试小说")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := &NovelStudioManifest{
		SchemaVersion:    1,
		Title:            "自动发现测试小说",
		ActiveAdaptation: novelStudioDefaultAdaptation,
	}
	if err := saveNovelStudioManifest(bookDir, manifest); err != nil {
		t.Fatal(err)
	}
	// Ensure settings has no registered novel project dirs.
	_, _ = settings.Update(func(s *settings.Settings) error {
		s.NovelProjectDir = ""
		s.NovelProjectDirs = nil
		return nil
	})

	rr := doReq(t, h, srv.Token, "GET", "/api/novel-studio/projects", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/novel-studio/projects -> %d: %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Items []struct {
			Dir   string `json:"dir"`
			Title string `json:"title"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range out.Items {
		if sameVaultPath(it.Dir, bookDir) && it.Title == "自动发现测试小说" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected auto-discovered novel project %q in items=%+v", bookDir, out.Items)
	}
}

func TestNovelStudioNativeBatchAndVideoMetadataRoundTrip(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	call := func(method, ep string, payload any) map[string]any {
		t.Helper()
		rr := doReq(t, h, srv.Token, method, ep, payload)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s %s -> %d: %s", method, ep, rr.Code, rr.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", ep, err, )
		}
		return out
	}

	parentDir := t.TempDir()
	created := call("POST", "/api/novel-studio/projects/create", map[string]any{
		"dir":            parentDir,
		"createSubdir":   true,
		"title":          "原生有声漫测试",
		"createAssetKit": true,
	})
	projDir := asString(created["dir"])

	// Write original chapter 1 & chapter 2, plus adaptation for chapter 1 and an N:1 bundle.
	ch1Key := "01-正文/001-第一章.md"
	ch2Key := "01-正文/002-第二章.md"
	_ = call("PUT", "/api/novel-studio/chapter/original", map[string]any{
		"dir":     projDir,
		"key":     ch1Key,
		"title":   "第一章 雪夜",
		"content": "大雪落在宫墙之上，长公主握紧玉佩。",
	})
	_ = call("PUT", "/api/novel-studio/chapter/original", map[string]any{
		"dir":     projDir,
		"key":     ch2Key,
		"title":   "第二章 破阵",
		"content": "铁骑踏破城门，火光映亮长街。",
	})
	savedAdapt := call("PUT", "/api/novel-studio/chapter/adaptation", map[string]any{
		"dir":        projDir,
		"adaptation": novelStudioDefaultAdaptation,
		"sourceKey":  ch1Key,
		"title":      "第一章 雪夜",
		"content":    "## 场1 外 · 宫墙 · 夜\n[画面] 长公主立于雪中握紧玉佩。\n[旁白] 那夜大雪封城。",
	})
	adPath := asString(savedAdapt["adaptationPath"])

	// 1. Sync native batchId, topicId, videoPath, doneImages, status via chapterKey (auto-locating adaptation).
	sync1 := call("POST", "/api/novel-studio/chapter/sync-status", map[string]any{
		"dir":        projDir,
		"adaptation": novelStudioDefaultAdaptation,
		"chapterKey": ch1Key,
		"status":     "done",
		"batchId":    "xhsb_native_01",
		"topicId":    "tp_ep_01",
		"videoPath":  "/tmp/native_ep01.mp4",
		"doneImages": 7,
	})
	if sync1["ok"] != true {
		t.Fatalf("expected sync-status ok=true, got %+v", sync1)
	}

	// Stale expectedBatchId must be rejected without clobbering chapter metadata.
	staleBatch := call("POST", "/api/novel-studio/chapter/sync-status", map[string]any{
		"dir":             projDir,
		"adaptation":      novelStudioDefaultAdaptation,
		"adaptationPath":  adPath,
		"batchId":         "xhsb_old",
		"expectedBatchId": "xhsb_old",
		"doneImages":      0,
		"status":          "planned",
	})
	if staleBatch["ok"] != false {
		t.Fatalf("expected stale expectedBatchId to be rejected, got %+v", staleBatch)
	}

	// Verify YAML frontmatter persisted cleanly on disk.
	rawDisk, err := os.ReadFile(filepath.Join(projDir, novelStudioAdaptationsDir, novelStudioDefaultAdaptation, filepath.FromSlash(adPath)))
	if err != nil {
		t.Fatal(err)
	}
	diskMeta, _, _ := parseSimpleYAMLFrontmatter(string(rawDisk))
	if diskMeta["batchId"] != "xhsb_native_01" || diskMeta["topicId"] != "tp_ep_01" || diskMeta["videoPath"] != "/tmp/native_ep01.mp4" || diskMeta["doneImages"] != "7" {
		t.Fatalf("unexpected YAML frontmatter on disk: %+v", diskMeta)
	}

	// 2. Verify GET /api/novel-studio/tree surfaces batchId, topicId, videoPath, doneImages, status.
	tree := call("GET", "/api/novel-studio/tree?dir="+urlQueryEscape(projDir), nil)
	vols := tree["volumes"].([]any)
	vol0 := vols[0].(map[string]any)
	if int(vol0["doneChapters"].(float64)) != 1 {
		t.Fatalf("expected doneChapters=1, got %+v", vol0["doneChapters"])
	}
	chNode := vol0["chapters"].([]any)[0].(map[string]any)
	if asString(chNode["batchId"]) != "xhsb_native_01" ||
		asString(chNode["topicId"]) != "tp_ep_01" ||
		asString(chNode["videoPath"]) != "/tmp/native_ep01.mp4" ||
		int(chNode["doneImages"].(float64)) != 7 ||
		asString(chNode["status"]) != "done" {
		t.Fatalf("unexpected chapter node in tree: %+v", chNode)
	}

	// 3. Verify GET /api/novel-studio/chapter/read surfaces metadata both top-level and inside adaptationMeta.
	read1 := call("GET", "/api/novel-studio/chapter/read?dir="+urlQueryEscape(projDir)+"&key="+urlQueryEscape(ch1Key), nil)
	if asString(read1["batchId"]) != "xhsb_native_01" ||
		asString(read1["topicId"]) != "tp_ep_01" ||
		asString(read1["videoPath"]) != "/tmp/native_ep01.mp4" ||
		int(read1["doneImages"].(float64)) != 7 ||
		asString(read1["status"]) != "done" {
		t.Fatalf("unexpected top-level chapter/read fields: %+v", read1)
	}
	adMeta := read1["adaptationMeta"].(map[string]any)
	if asString(adMeta["batchId"]) != "xhsb_native_01" ||
		asString(adMeta["topicId"]) != "tp_ep_01" ||
		asString(adMeta["videoPath"]) != "/tmp/native_ep01.mp4" {
		t.Fatalf("unexpected adaptationMeta in chapter/read: %+v", adMeta)
	}

	// 4. Omitting videoPath preserves existing videoPath; passing explicit "" clears videoPath.
	_ = call("POST", "/api/novel-studio/chapter/sync-status", map[string]any{
		"dir":            projDir,
		"adaptation":     novelStudioDefaultAdaptation,
		"adaptationPath": adPath,
		"doneImages":     8,
	})
	read2 := call("GET", "/api/novel-studio/chapter/read?dir="+urlQueryEscape(projDir)+"&key="+urlQueryEscape(ch1Key), nil)
	if asString(read2["videoPath"]) != "/tmp/native_ep01.mp4" || int(read2["doneImages"].(float64)) != 8 {
		t.Fatalf("expected omitted videoPath to preserve existing value, got videoPath=%q doneImages=%v", asString(read2["videoPath"]), read2["doneImages"])
	}

	_ = call("POST", "/api/novel-studio/chapter/sync-status", map[string]any{
		"dir":            projDir,
		"adaptation":     novelStudioDefaultAdaptation,
		"adaptationPath": adPath,
		"videoPath":      "",
	})
	read3 := call("GET", "/api/novel-studio/chapter/read?dir="+urlQueryEscape(projDir)+"&key="+urlQueryEscape(ch1Key), nil)
	if asString(read3["videoPath"]) != "" {
		t.Fatalf("expected explicit empty videoPath to clear value, got %q", asString(read3["videoPath"]))
	}

	// 5. N:1 bundle also exposes batchId, topicId, videoPath in tree.bundles.
	bundle := call("POST", "/api/novel-studio/adaptations/bundle", map[string]any{
		"dir":        projDir,
		"adaptation": novelStudioDefaultAdaptation,
		"title":      "合集第1集",
		"sourceKeys": []string{ch1Key, ch2Key},
	})
	bPath := asString(bundle["adaptationPath"])
	_ = call("POST", "/api/novel-studio/chapter/sync-status", map[string]any{
		"dir":            projDir,
		"adaptation":     novelStudioDefaultAdaptation,
		"adaptationPath": bPath,
		"batchId":        "xhsb_bundle_01",
		"topicId":        "tp_bundle_01",
		"videoPath":      "/tmp/bundle_01.mp4",
		"doneImages":     5,
		"status":         "done",
	})
	treeWithBundle := call("GET", "/api/novel-studio/tree?dir="+urlQueryEscape(projDir), nil)
	bundles := treeWithBundle["bundles"].([]any)
	if len(bundles) != 1 {
		t.Fatalf("expected 1 bundle, got %d", len(bundles))
	}
	bObj := bundles[0].(map[string]any)
	if asString(bObj["batchId"]) != "xhsb_bundle_01" ||
		asString(bObj["topicId"]) != "tp_bundle_01" ||
		asString(bObj["videoPath"]) != "/tmp/bundle_01.mp4" ||
		int(bObj["doneImages"].(float64)) != 5 {
		t.Fatalf("unexpected bundle metadata in tree: %+v", bObj)
	}
}

func TestNovelStudioLegacyCanvasZeroDataLossResolution(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	call := func(method, ep string, payload any) map[string]any {
		t.Helper()
		rr := doReq(t, h, srv.Token, method, ep, payload)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s %s -> %d: %s", method, ep, rr.Code, rr.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", ep, err)
		}
		return out
	}

	parentDir := t.TempDir()
	created := call("POST", "/api/novel-studio/projects/create", map[string]any{
		"dir":          parentDir,
		"createSubdir": true,
		"title":        "001 护国长公主",
	})
	projDir := asString(created["dir"])

	// Chapter 1: Legacy chapter with ONLY canvasId: "cv_legacy_1" in adaptation frontmatter.
	ch1Key := "01-正文/001-第一章.md"
	ch2Key := "01-正文/002-第二章.md"
	_ = call("PUT", "/api/novel-studio/chapter/original", map[string]any{
		"dir":     projDir,
		"key":     ch1Key,
		"title":   "第一章 归京",
		"content": "护国长公主班师回朝，雪满朱雀大街。",
	})
	_ = call("PUT", "/api/novel-studio/chapter/original", map[string]any{
		"dir":     projDir,
		"key":     ch2Key,
		"title":   "第二章 朝堂",
		"content": "金銮殿上群臣寂静。",
	})

	adaptDir := filepath.Join(projDir, novelStudioAdaptationsDir, novelStudioDefaultAdaptation, "01-正文")
	if err := os.MkdirAll(adaptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyCh1MD := renderSimpleYAMLFrontmatter(map[string]string{
		"type":      "novel_adaptation",
		"title":     "第一章 归京",
		"sourceKey": ch1Key,
		"status":    "rewritten",
		"canvasId":  "cv_legacy_1",
	}, []string{"type", "title", "sourceKey", "status", "canvasId"}, "## 场1 外 · 长街 · 白日\n[画面] 长公主骑马踏雪入城。\n")
	if err := os.WriteFile(filepath.Join(adaptDir, "001-第一章.md"), []byte(legacyCh1MD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Chapter 2: Legacy chapter whose canvas doc stores stringified JSON and has a planned-only batch (0 images generated).
	legacyCh2MD := renderSimpleYAMLFrontmatter(map[string]string{
		"type":      "novel_adaptation",
		"title":     "第二章 朝堂",
		"sourceKey": ch2Key,
		"status":    "rewritten",
		"canvasId":  "cv_legacy_str",
	}, []string{"type", "title", "sourceKey", "status", "canvasId"}, "## 场1 内 · 大殿 · 白日\n[画面] 群臣肃立。\n")
	if err := os.WriteFile(filepath.Join(adaptDir, "002-第二章.md"), []byte(legacyCh2MD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed canvas doc cv_legacy_1 -> novel_director with batchId "b_legacy_1".
	canvas1Raw, _ := json.Marshal(map[string]any{
		"nodes": []map[string]any{
			{"id": "src_1", "type": "novel_source"},
			{"id": "dir_1", "type": "novel_director", "batchId": "b_legacy_1"},
			{"id": "vid_1", "type": "novel_video"},
		},
	})
	if err := srv.DB.PutDoc(&store.Doc{ID: "cv_legacy_1", Kind: "canvas", Name: "第一章画布", Data: canvas1Raw}); err != nil {
		t.Fatal(err)
	}

	// Seed xhs_batch doc b_legacy_1 with item ep_1 and 6 generated slides.
	slides := make([]BatchSlidePlan, 6)
	for i := range slides {
		slides[i] = BatchSlidePlan{
			Index:   i,
			Theme:   fmt.Sprintf("第 %d 镜画面描述", i+1),
			Layout:  "SB-006",
			ImageID: fmt.Sprintf("img_legacy_%d", i+1),
		}
	}
	batch1Raw, _ := json.Marshal(XHSBatchDoc{
		ID:           "b_legacy_1",
		Title:        "001 护国长公主 · 第一章",
		WorkflowKind: WorkflowKindNovelPromo,
		Status:       "completed",
		Items: []BatchTopicItem{
			{
				ID:         "ep_1",
				Index:      0,
				Topic:      "第一章 归京",
				ImageCount: 6,
				Enabled:    true,
				Status:     "done",
				PlanSlides: slides,
			},
		},
	})
	if err := srv.DB.PutDoc(&store.Doc{ID: "b_legacy_1", Kind: xhsBatchDocKind, Name: "第一章批次", Data: batch1Raw}); err != nil {
		t.Fatal(err)
	}

	// Seed novel_video timeline nv_b_legacy_1_ep_1 with videoPath "/tmp/out.mp4".
	if err := srv.saveNovelVideoTimeline(&NovelVideoTimeline{
		BatchID:   "b_legacy_1",
		TopicID:   "ep_1",
		Title:     "第一章 归京",
		VideoPath: "/tmp/out.mp4",
		Status:    "done",
	}); err != nil {
		t.Fatal(err)
	}

	// Seed stringified canvas doc cv_legacy_str -> planned-only batch b_legacy_2 (3 planned slides, 0 generated images).
	innerStrJSON := `{"nodes":[{"id":"dir_2","type":"novel_director","batchId":"b_legacy_2"}]}`
	stringifiedCanvasRaw, _ := json.Marshal(innerStrJSON)
	if err := srv.DB.PutDoc(&store.Doc{ID: "cv_legacy_str", Kind: "canvas", Name: "第二章画布", Data: stringifiedCanvasRaw}); err != nil {
		t.Fatal(err)
	}
	batch2Raw, _ := json.Marshal(XHSBatchDoc{
		ID:           "b_legacy_2",
		WorkflowKind: WorkflowKindNovelPromo,
		Status:       "paused_plan_review",
		Items: []BatchTopicItem{
			{
				ID:         "ep_2",
				Topic:      "第二章 朝堂",
				ImageCount: 3,
				Enabled:    true,
				Status:     "plan_ready",
				PlanSlides: []BatchSlidePlan{{Index: 0, Theme: "镜1"}, {Index: 1, Theme: "镜2"}, {Index: 2, Theme: "镜3"}},
			},
		},
	})
	if err := srv.DB.PutDoc(&store.Doc{ID: "b_legacy_2", Kind: xhsBatchDocKind, Name: "第二章批次", Data: batch2Raw}); err != nil {
		t.Fatal(err)
	}

	// Verify GET /api/novel-studio/tree resolves legacy chapter 1 & chapter 2 with zero data loss!
	tree := call("GET", "/api/novel-studio/tree?dir="+urlQueryEscape(projDir), nil)
	vol0 := tree["volumes"].([]any)[0].(map[string]any)
	if int(vol0["doneChapters"].(float64)) != 1 {
		t.Fatalf("expected volume doneChapters=1 after live resolution, got %+v", vol0["doneChapters"])
	}
	chs := vol0["chapters"].([]any)
	c1 := chs[0].(map[string]any)
	if asString(c1["batchId"]) != "b_legacy_1" ||
		asString(c1["topicId"]) != "ep_1" ||
		int(c1["doneImages"].(float64)) != 6 ||
		asString(c1["status"]) != "done" ||
		asString(c1["videoPath"]) != "/tmp/out.mp4" {
		t.Fatalf("unexpected resolved legacy chapter 1 in tree: %+v", c1)
	}
	c2 := chs[1].(map[string]any)
	c2Done, _ := c2["doneImages"].(float64)
	if asString(c2["batchId"]) != "b_legacy_2" ||
		asString(c2["topicId"]) != "ep_2" ||
		int(c2Done) != 0 ||
		asString(c2["status"]) != "planned" {
		t.Fatalf("unexpected resolved planned legacy chapter 2 in tree: %+v", c2)
	}

	// Verify GET /api/novel-studio/chapter/read resolves legacy chapter 1 both top-level and in adaptationMeta!
	readCh1 := call("GET", "/api/novel-studio/chapter/read?dir="+urlQueryEscape(projDir)+"&key="+urlQueryEscape(ch1Key), nil)
	if asString(readCh1["batchId"]) != "b_legacy_1" ||
		asString(readCh1["topicId"]) != "ep_1" ||
		int(readCh1["doneImages"].(float64)) != 6 ||
		asString(readCh1["status"]) != "done" ||
		asString(readCh1["videoPath"]) != "/tmp/out.mp4" {
		t.Fatalf("unexpected resolved legacy chapter 1 in chapter/read: %+v", readCh1)
	}
	adMeta := readCh1["adaptationMeta"].(map[string]any)
	if asString(adMeta["batchId"]) != "b_legacy_1" ||
		asString(adMeta["topicId"]) != "ep_1" ||
		asString(adMeta["doneImages"]) != "6" ||
		asString(adMeta["status"]) != "done" ||
		asString(adMeta["videoPath"]) != "/tmp/out.mp4" {
		t.Fatalf("unexpected adaptationMeta in legacy chapter/read: %+v", adMeta)
	}
}

func urlQueryEscape(s string) string {
	r := strings.NewReplacer("%", "%25", " ", "%20", "&", "%26", "+", "%2B", "?", "%3F", "#", "%23", "=", "%3D")
	return r.Replace(s)
}

func TestNovelStudioManifestConcurrentAtomicAndEmptyRecovery(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	projDir := filepath.Join(t.TempDir(), "并发读写测试小说")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Empty 0-byte novel.json auto-recovers instead of throwing "unexpected end of JSON input" (#992).
	if err := os.WriteFile(filepath.Join(projDir, novelStudioManifestFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	recovered, err := loadNovelStudioManifest(projDir)
	if err != nil {
		t.Fatalf("expected 0-byte novel.json to recover cleanly, got err=%v", err)
	}
	if recovered.Title != "并发读写测试小说" || recovered.ActiveAdaptation != novelStudioDefaultAdaptation {
		t.Fatalf("unexpected recovered manifest: %+v", recovered)
	}

	if err := saveNovelStudioManifest(projDir, recovered); err != nil {
		t.Fatal(err)
	}

	// 2. Concurrent writers (reading-state / manifest saves) + readers (assets/sync & loadNovelStudioManifest)
	// must never expose a 0-byte truncated file or fail with "unexpected end of JSON input".
	errCh := make(chan error, 32)
	done := make(chan struct{})
	var writerWG, readerWG sync.WaitGroup
	for w := 0; w < 4; w++ {
		writerWG.Add(1)
		go func(worker int) {
			defer writerWG.Done()
			for i := 0; i < 60; i++ {
				cp := *recovered
				cp.LastRead = &NovelLastRead{
					ChapterKey:   "01-正文/001.md",
					SegmentIndex: worker*100 + i,
					Mode:         "original",
				}
				if sErr := saveNovelStudioManifest(projDir, &cp); sErr != nil {
					select {
					case errCh <- sErr:
					default:
					}
					return
				}
			}
		}(w)
	}
	for r := 0; r < 6; r++ {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-done:
					return
				default:
					if _, lErr := loadNovelStudioManifest(projDir); lErr != nil {
						select {
						case errCh <- lErr:
						default:
						}
						return
					}
					req := httptest.NewRequest(http.MethodPost, "/api/novel-studio/assets/sync", strings.NewReader(`{"dir":`+mustJSONString(projDir)+`}`))
					req.Header.Set("Content-Type", "application/json")
					if _, sErr := srv.novelStudioSyncAssets(httptest.NewRecorder(), req); sErr != nil {
						select {
						case errCh <- sErr:
						default:
						}
						return
					}
				}
			}
		}()
	}

	writerWG.Wait()
	close(done)
	readerWG.Wait()
	select {
	case cErr := <-errCh:
		t.Fatalf("concurrent manifest/assets sync error: %v", cErr)
	default:
	}
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
