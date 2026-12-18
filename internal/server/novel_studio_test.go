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
				"name":       "韩师弟",
				"aliases":    []string{"厉飞雨"},
				"scope":      "core",
				"appearance": "皮肤黝黑、相貌平平的沉稳青年，青衫长袍",
				"looks":      []map[string]any{{"label": "筑基青衫装", "appearance": "青色道袍，腰悬灵兽袋"}},
				"selected":   true,
			},
		},
	})
	if int(apply2["mergedChars"].(float64)) != 1 || int(apply2["addedChars"].(float64)) != 0 {
		t.Fatalf("expected alias merge without duplicate, got %+v", apply2)
	}
}

func TestNovelStudioMotionComicRewriteFormat(t *testing.T) {
	sk := getNovelRewriteSkill("motion_comic")
	if sk.ID != "motion_comic" || sk.DefaultFormat != "motion_comic" {
		t.Fatalf("unexpected motion_comic skill: %+v", sk)
	}
	if eff := resolveEffectiveRewriteFormat("", sk); eff != "motion_comic" {
		t.Fatalf("expected motion_comic default format, got %q", eff)
	}
	// Default limits: 30 / 14 / 12
	n, d, m := resolveMotionComicLimits(NovelAdaptationRecipe{})
	if n != 30 || d != 14 || m != 12 {
		t.Fatalf("expected default limits 30/14/12, got %d/%d/%d", n, d, m)
	}
	// Clamp bounds
	n, d, m = resolveMotionComicLimits(NovelAdaptationRecipe{NarrationMaxRunes: 3, DialogueMaxRunes: 500, MonologueMaxRunes: 1})
	if n != 10 || d != 80 || m != 4 {
		t.Fatalf("expected clamped limits 10/80/4, got %d/%d/%d", n, d, m)
	}
	// Custom limits reflected in prompt instructions without rendering flags
	rec := NovelAdaptationRecipe{
		Name:              "动态漫版",
		Preset:            "motion_comic",
		Format:            "motion_comic",
		NarrationMaxRunes: 25,
		DialogueMaxRunes:  10,
		MonologueMaxRunes: 8,
	}
	inst := novelRewriteFormatInstructions("motion_comic", rec)
	for _, want := range []string{"第 01 拍", "画面", "旁白", "对话", "独白", "VO", "音效", "每拍必有", "≤ 25 字", "≤ 10 字", "≤ 8 字"} {
		if !strings.Contains(inst, want) {
			t.Fatalf("expected %q in motion_comic instructions", want)
		}
	}
	for _, forbid := range []string{"是否进画面", "仅口播不进图"} {
		if strings.Contains(inst, forbid) {
			t.Fatalf("unexpected rendering flag %q in motion_comic instructions", forbid)
		}
	}
	// Round-trip recipe save/load
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, "02-改写稿", "动态漫版"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveAdaptationRecipe(proj, "动态漫版", rec); err != nil {
		t.Fatalf("saveAdaptationRecipe: %v", err)
	}
	loaded := loadAdaptationRecipe(proj, "动态漫版")
	if loaded.Format != "motion_comic" || loaded.NarrationMaxRunes != 25 || loaded.DialogueMaxRunes != 10 || loaded.MonologueMaxRunes != 8 {
		t.Fatalf("unexpected loaded recipe: %+v", loaded)
	}
}

func urlQueryEscape(s string) string {
	r := strings.NewReplacer("%", "%25", " ", "%20", "&", "%26", "+", "%2B", "?", "%3F", "#", "%23", "=", "%3D")
	return r.Replace(s)
}
