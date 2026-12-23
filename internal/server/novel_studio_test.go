package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func urlQueryEscape(s string) string {
	r := strings.NewReplacer("%", "%25", " ", "%20", "&", "%26", "+", "%2B", "?", "%3F", "#", "%23", "=", "%3D")
	return r.Replace(s)
}
