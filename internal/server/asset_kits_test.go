package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/store"
)

func TestAssetKitLifecycleAndDirectDeletion(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()
	pngDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyPNG(t))

	// 1. Default inbox kit is automatically provisioned and cannot be deleted.
	rrList := doReq(t, h, srv.Token, "GET", "/api/asset-kits", nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("list kits failed: %d %s", rrList.Code, rrList.Body.String())
	}
	var listRes struct {
		DefaultKitID string `json:"defaultKitId"`
		Items        []struct {
			ID             string `json:"id"`
			IsDefaultInbox bool   `json:"isDefaultInbox"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rrList.Body.Bytes(), &listRes); err != nil {
		t.Fatal(err)
	}
	if listRes.DefaultKitID != defaultAssetKitID || len(listRes.Items) != 1 || !listRes.Items[0].IsDefaultInbox {
		t.Fatalf("unexpected default kit list: %+v", listRes)
	}
	if rrDelDef := doReq(t, h, srv.Token, "DELETE", "/api/asset-kits/"+defaultAssetKitID, nil); rrDelDef.Code == http.StatusOK {
		t.Fatalf("expected deleting default kit to be rejected")
	}

	// 2. Create an IP kit with defaultStyleId.
	rrCreate := doReq(t, h, srv.Token, "POST", "/api/asset-kits", map[string]any{
		"name":           "情侣日常 IP",
		"summary":        "温馨手绘淡彩夫妻日常",
		"defaultStyleId": "FH-031",
		"styleRefs":      []string{"FH-031", "FD-020"},
	})
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create kit failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var kitRes struct {
		Kit AssetKit `json:"kit"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &kitRes)
	kitID := kitRes.Kit.ID
	if kitID == "" || kitRes.Kit.DefaultStyleID != "FH-031" {
		t.Fatalf("unexpected created kit: %+v", kitRes.Kit)
	}

	// 3. Upsert character with staged image and then save a new_look in a different style.
	rrChar := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items", map[string]any{
		"kind":    "character",
		"styleId": "FH-031",
		"dataUrl": pngDataURL,
		"character": map[string]any{
			"id":         "char_linwan",
			"name":       "林晚",
			"roleTag":    "女主",
			"appearance": "26岁齐肩黑发，浅杏色针织衫",
		},
	})
	if rrChar.Code != http.StatusOK {
		t.Fatalf("upsert char failed: %d %s", rrChar.Code, rrChar.Body.String())
	}
	_ = json.Unmarshal(rrChar.Body.Bytes(), &kitRes)
	if len(kitRes.Kit.Characters) != 1 || len(kitRes.Kit.Characters[0].RefSpecs) == 0 {
		t.Fatalf("expected 1 character with staged ref: %+v", kitRes.Kit.Characters)
	}
	stagedPath := kitRes.Kit.Characters[0].RefSpecs[0].Path
	if !isPathUnderDir(stagedPath, filepath.Join(appdir.AssetKits(), kitID)) {
		t.Fatalf("expected staged path inside kit dir, got %s", stagedPath)
	}

	rrNewLook := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items", map[string]any{
		"kind":      "character",
		"lookMode":  "new_look",
		"lookLabel": "Q版表情包",
		"styleId":   "AN-008",
		"dataUrl":   pngDataURL,
		"character": map[string]any{
			"id":         "char_linwan",
			"name":       "林晚",
			"appearance": "Q版圆脸林晚，浅杏色毛衣",
		},
	})
	if rrNewLook.Code != http.StatusOK {
		t.Fatalf("add new_look failed: %d %s", rrNewLook.Code, rrNewLook.Body.String())
	}
	kitRes = struct {
		Kit AssetKit `json:"kit"`
	}{}
	_ = json.Unmarshal(rrNewLook.Body.Bytes(), &kitRes)
	if len(kitRes.Kit.Characters[0].Looks) != 3 || !kitRes.Kit.Characters[0].Looks[0].IsBaseModel || kitRes.Kit.Characters[0].Looks[2].StyleID != "AN-008" {
		t.Fatalf("expected 3 looks (base model + 2 outfits) with AN-008, got %+v", kitRes.Kit.Characters[0].Looks)
	}

	// 4. Switch kit default style without clearing refs -> untagged previous look inherits FH-031.
	rrSw := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/switch-style", map[string]any{
		"styleId":   "FD-020",
		"clearRefs": false,
	})
	if rrSw.Code != http.StatusOK {
		t.Fatalf("switch-style failed: %d %s", rrSw.Code, rrSw.Body.String())
	}
	kitRes = struct {
		Kit AssetKit `json:"kit"`
	}{}
	_ = json.Unmarshal(rrSw.Body.Bytes(), &kitRes)
	if kitRes.Kit.DefaultStyleID != "FD-020" || len(kitRes.Kit.Characters[0].Looks) != 3 || kitRes.Kit.Characters[0].Looks[1].StyleID != "FH-031" {
		t.Fatalf("expected look 0 tagged FH-031 after style switch, got %+v", kitRes.Kit.Characters[0].Looks)
	}

	// 5. Add a prompt snippet with variable placeholder and verify category normalization.
	rrPrm := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items", map[string]any{
		"kind": "prompt",
		"prompt": map[string]any{
			"category": "文案",
			"title":    "吐槽开场",
			"content":  "和{{角色名}}结婚第7天，我还是没忍住……",
		},
	})
	if rrPrm.Code != http.StatusOK {
		t.Fatalf("upsert prompt failed: %d %s", rrPrm.Code, rrPrm.Body.String())
	}
	_ = json.Unmarshal(rrPrm.Body.Bytes(), &kitRes)
	if len(kitRes.Kit.Prompts) != 1 || kitRes.Kit.Prompts[0].Category != "copy" {
		t.Fatalf("expected normalized copy prompt, got %+v", kitRes.Kit.Prompts)
	}
	promptID := kitRes.Kit.Prompts[0].ID

	// 6. Transfer (copy) prompt to default kit.
	rrTx := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items/transfer", map[string]any{
		"mode":        "copy",
		"targetKitId": defaultAssetKitID,
		"kind":        "prompt",
		"itemId":      promptID,
	})
	if rrTx.Code != http.StatusOK {
		t.Fatalf("transfer prompt failed: %d %s", rrTx.Code, rrTx.Body.String())
	}
	rrDef := doReq(t, h, srv.Token, "GET", "/api/asset-kits/"+defaultAssetKitID, nil)
	var defRes struct {
		Kit AssetKit `json:"kit"`
	}
	_ = json.Unmarshal(rrDef.Body.Bytes(), &defRes)
	if len(defRes.Kit.Prompts) != 1 || defRes.Kit.Prompts[0].ID == promptID {
		t.Fatalf("expected copied prompt with new ID in default kit, got %+v", defRes.Kit.Prompts)
	}

	// Delete the asset and its unshared staged image in one step.
	rrSoft := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items/delete", map[string]any{
		"kind":   "character",
		"itemId": "char_linwan",
	})
	if rrSoft.Code != http.StatusOK {
		t.Fatalf("soft delete failed: %d %s", rrSoft.Code, rrSoft.Body.String())
	}
	_ = json.Unmarshal(rrSoft.Body.Bytes(), &kitRes)
	if len(kitRes.Kit.Characters) != 0 || strings.Contains(rrSoft.Body.String(), "char_linwan") {
		t.Fatalf("deleted item still present: %s", rrSoft.Body.String())
	}
	if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
		t.Fatalf("orphan remains: %v", err)
	}
}

func TestAssetKitLegacyMigrationIdempotentAndSlimNovelProject(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()

	// Seed legacy docs directly before migration runs.
	_ = srv.DB.PutDoc(&store.Doc{
		Kind: "asset_category",
		ID:   "cat_brand",
		Name: "品牌元素",
		Data: json.RawMessage(`{"key":"cat_brand","label":"品牌元素"}`),
	})
	_ = srv.DB.PutDoc(&store.Doc{
		Kind: "asset",
		ID:   "MY-AS-900",
		Name: "咖啡Logo",
		Data: json.RawMessage(`{"id":"MY-AS-900","kind":"cat_brand","name":"咖啡Logo","image":"/tmp/logo.png","tags":["logo"]}`),
	})
	_ = srv.DB.PutDoc(&store.Doc{
		Kind: novelBibleDocKind,
		ID:   "nb_legacy_1",
		Name: "老设定集",
		Data: json.RawMessage(`{"id":"nb_legacy_1","title":"老设定集","style":"FA-036","characters":[{"id":"c1","name":"韩立","appearance":"普通黑衣青年"}]}`),
	})
	_ = srv.DB.PutDoc(&store.Doc{
		Kind: personaDocKind,
		ID:   "pers_legacy_1",
		Name: "老博主",
		Data: json.RawMessage(`{"id":"pers_legacy_1","name":"老博主","niche":"手冲咖啡","defaultStyle":"FH-031"}`),
	})
	_ = srv.DB.PutDoc(&store.Doc{
		Kind: novelProjectDocKind,
		ID:   "np_legacy_1",
		Name: "凡人修仙",
		Data: json.RawMessage(`{"id":"np_legacy_1","title":"凡人修仙","style":"AN-008","deletedCharacters":["墨大夫"],"vault":{"title":"凡人修仙","characters":[{"id":"c1","name":"韩立","appearance":"黑衣"}]}}`),
	})

	// Run migration twice to verify idempotency.
	srv.EnsureAssetKitsMigrated()
	srv.assetKitMigrated.Store(false)
	_ = srv.DB.DeleteKV(assetKitsMigratedKVKey)
	srv.EnsureAssetKitsMigrated()

	// Legacy docs should be cleaned up.
	for _, kind := range []string{"asset", "asset_category", novelBibleDocKind, personaDocKind} {
		if docs, _ := srv.DB.ListDocs(kind, true); len(docs) != 0 {
			t.Fatalf("expected legacy kind %q cleared, found %d", kind, len(docs))
		}
	}

	// Default kit should contain migrated ref & category.
	defKit, err := srv.loadAssetKitDocUnlocked(defaultAssetKitID)
	if err != nil || len(defKit.Refs) != 1 || defKit.Refs[0].ID != "MY-AS-900" || len(defKit.RefCategories) != 1 {
		t.Fatalf("unexpected default kit after migration: %+v err=%v", defKit, err)
	}

	// Persisted novel_project doc must be slim (NO vault or deletedCharacters), while loadNovelProject hydrates them.
	rawDoc, err := srv.DB.GetDoc(novelProjectDocKind, "np_legacy_1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawDoc.Data), `"vault"`) || strings.Contains(string(rawDoc.Data), `"deletedCharacters"`) {
		t.Fatalf("persisted novel_project should not contain vault or deletedCharacters: %s", string(rawDoc.Data))
	}
	proj, err := srv.loadNovelProject("np_legacy_1")
	if err != nil || proj.AssetKitID == "" || len(proj.Vault.Characters) != 1 || len(proj.DeletedCharacters) != 0 {
		t.Fatalf("expected hydrated novel project, got %+v err=%v", proj, err)
	}

	// Deleting NovelProject preserves linked AssetKit.
	h := srv.Handler()
	if rr := doReq(t, h, srv.Token, "DELETE", "/api/canvas/novel/projects/np_legacy_1", nil); rr.Code != http.StatusOK {
		t.Fatalf("delete novel project failed: %d", rr.Code)
	}
	if _, err := srv.DB.GetDoc(assetKitDocKind, proj.AssetKitID); err != nil {
		t.Fatalf("linked AssetKit should be preserved after deleting NovelProject: %v", err)
	}
}

func TestAssetKitZipExportImportRoundTrip(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()
	pngDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tinyPNG(t))

	// Create kit with a character, a prompt, a missing style ID, and a soft-deleted item.
	rrCreate := doReq(t, h, srv.Token, "POST", "/api/asset-kits", map[string]any{
		"name":           "导出测试库",
		"defaultStyleId": "MISSING-STYLE-999",
		"styleRefs":      []string{"MISSING-STYLE-999"},
	})
	var cRes struct {
		Kit AssetKit `json:"kit"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &cRes)
	kitID := cRes.Kit.ID

	_ = doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items", map[string]any{
		"kind":    "character",
		"dataUrl": pngDataURL,
		"character": map[string]any{
			"id":         "char_keep",
			"name":       "保留角色",
			"appearance": "白衬衫黑发",
		},
	})
	_ = doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items", map[string]any{
		"kind": "character",
		"character": map[string]any{
			"id":         "char_trash",
			"name":       "回收站角色",
			"appearance": "不应被导出",
		},
	})
	_ = doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items/delete", map[string]any{
		"kind":   "character",
		"itemId": "char_trash",
	})
	_ = doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items", map[string]any{
		"kind": "prompt",
		"prompt": map[string]any{
			"category": "copy",
			"title":    "测试文案",
			"content":  "你好 {{角色名}}",
		},
	})

	// Export zip.
	rrExp := doReq(t, h, srv.Token, "GET", "/api/asset-kits/"+kitID+"/export", nil)
	if rrExp.Code != http.StatusOK {
		t.Fatalf("export failed: %d %s", rrExp.Code, rrExp.Body.String())
	}
	zipBytes := rrExp.Body.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("invalid exported zip: %v", err)
	}
	hasKitJSON, hasImg := false, false
	for _, f := range zr.File {
		if f.Name == "kit.json" {
			hasKitJSON = true
		}
		if strings.HasPrefix(f.Name, "images/") {
			hasImg = true
		}
	}
	if !hasKitJSON || !hasImg {
		t.Fatalf("expected kit.json and images/ in zip (hasKitJSON=%v hasImg=%v)", hasKitJSON, hasImg)
	}

	// Import zip via multipart/form-data.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "export.handraw-kit.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(zipBytes)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8787/api/asset-kits/import", &body)
	req.Host = "127.0.0.1:8787"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Handraw-Token", srv.Token)
	rrImp := httptest.NewRecorder()
	h.ServeHTTP(rrImp, req)
	if rrImp.Code != http.StatusOK {
		t.Fatalf("import failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impRes struct {
		Kit            AssetKit `json:"kit"`
		MissingStyles  []string `json:"missingStyles"`
		ImportedImages int      `json:"importedImages"`
	}
	if err := json.Unmarshal(rrImp.Body.Bytes(), &impRes); err != nil {
		t.Fatal(err)
	}
	if impRes.Kit.ID == kitID || impRes.Kit.Name != "导出测试库（导入）" {
		t.Fatalf("expected new ID and deduplicated name, got id=%s name=%s", impRes.Kit.ID, impRes.Kit.Name)
	}
	if len(impRes.Kit.Characters) != 1 || impRes.Kit.Characters[0].Name != "保留角色" {
		t.Fatalf("expected only the active character after import: %+v", impRes.Kit)
	}
	if impRes.ImportedImages < 1 || len(impRes.Kit.Characters[0].RefSpecs) == 0 {
		t.Fatalf("expected imported staged image: %+v", impRes)
	}
	if _, err := os.Stat(impRes.Kit.Characters[0].RefSpecs[0].Path); err != nil {
		t.Fatalf("imported image missing on disk: %v", err)
	}
	if len(impRes.MissingStyles) != 1 || impRes.MissingStyles[0] != "MISSING-STYLE-999" {
		t.Fatalf("expected missing style MISSING-STYLE-999, got %v", impRes.MissingStyles)
	}
}

func TestAssetKitBatchGenPlanning(t *testing.T) {
	kit := &AssetKit{
		ID:             "kit_plan_test",
		DefaultStyleID: "FD-010",
		Characters: []NovelCharacter{
			{
				ID:           "c1",
				Name:         "林遥",
				BaseFeatures: "面容清瘦",
				Appearance:   "青衫青年",
				Looks: []NovelCharacterLook{
					{ID: "lk0", Label: "默认常态", Appearance: "青衫青年"},
					{ID: "lk1", Label: "荒漠行装", Appearance: "披风斗笠", LockBaseRef: true},
				},
			},
			{
				ID:         "c2",
				Name:       "已有图角色",
				Appearance: "灰袍老者",
				RefSpecs:   []generateItemRef{{Path: "/tmp/c2.png"}},
				Looks: []NovelCharacterLook{
					{ID: "lk_done", Label: "默认常态", RefSpecs: []generateItemRef{{Path: "/tmp/c2.png"}}},
				},
			},
		},
		Props: []NovelProp{
			{ID: "p1", Name: "青铜镜", Description: "古旧铜镜"},
			{ID: "p2", Name: "已有图道具", Description: "木匣", RefSpecs: []generateItemRef{{Path: "/tmp/p2.png"}}},
		},
		Scenes: []NovelScene{
			{ID: "s1", Name: "荒城城门", Description: "黄沙石城"},
		},
	}

	// Default skipExisting=true, includeExtraLooks=false: c1(1) + p1(1) + s1(1) = 3, skipped c2+p2 = 2
	units, total, skipped := planAssetKitBatchGen(kit, assetKitBatchGenReq{})
	if len(units) != 3 || total != 3 || skipped != 2 {
		t.Fatalf("expected 3 units / 3 imgs / 2 skipped, got units=%d total=%d skipped=%d", len(units), total, skipped)
	}
	if units[0].kind != "character" || len(units[0].steps) != 1 || units[0].steps[0].layout != "IP-002" {
		t.Fatalf("unexpected primary char step: %+v", units[0])
	}

	// includeExtraLooks=true: c1 gets 2 ordered steps (lk0 primary, lk1 lockBaseRef=true)
	units2, total2, _ := planAssetKitBatchGen(kit, assetKitBatchGenReq{
		Items:             []assetKitBatchGenTarget{{Kind: "character", ItemID: "c1"}},
		IncludeExtraLooks: true,
	})
	if len(units2) != 1 || total2 != 2 {
		t.Fatalf("expected 1 char unit with 2 looks, got units=%d total=%d", len(units2), total2)
	}
	if units2[0].steps[0].lookID != "lk0" || units2[0].steps[1].lookID != "lk1" || !units2[0].steps[1].lockBaseRef {
		t.Fatalf("unexpected multi-look ordering/lockBaseRef: %+v", units2[0].steps)
	}

	// skipExisting=false regenerates already-imaged prop p2
	skipFalse := false
	units3, total3, skipped3 := planAssetKitBatchGen(kit, assetKitBatchGenReq{
		Items:        []assetKitBatchGenTarget{{Kind: "prop", ItemID: "p2"}},
		SkipExisting: &skipFalse,
	})
	if len(units3) != 1 || total3 != 1 || skipped3 != 0 {
		t.Fatalf("expected p2 regenerated when skipExisting=false, got units=%d total=%d skipped=%d", len(units3), total3, skipped3)
	}
}

func TestAssetKitMultiLookDeriveModesAndDAG(t *testing.T) {
	// 1. Auto-inference of 5 derive modes from look labels/period tags
	cases := [][2]string{
		{"青铜面具夜行版", "lock_outfit"},
		{"中年沧桑期", "age_shift"},
		{"玄铁甲·战损血污", "state_variant"},
		{"妖化兽形变身", "independent"},
		{"冬季大衣常服", "lock_face"},
	}
	for _, tc := range cases {
		if got := inferLookDeriveMode(tc[0], "", ""); got != tc[1] {
			t.Fatalf("inferLookDeriveMode(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}

	// 2. Topological DAG wave ordering:
	// lk0 (base) -> Wave 0 (alongside lk_indep which is independent)
	// lk1 (armor, src=lk0) & lk2 (mask, src=lk0, lock_outfit) -> Wave 1
	// lk3 (battle-damaged armor, src=lk1, state_variant) -> Wave 2
	kit := &AssetKit{
		ID:             "kit_dag_test",
		DefaultStyleID: "FD-010",
		Characters: []NovelCharacter{{
			ID:           "c1",
			Name:         "林遥",
			BaseFeatures: "清瘦、眉尾细疤",
			Looks: []NovelCharacterLook{
				{ID: "lk0", Label: "默认常态", Appearance: "青衫"},
				{ID: "lk3", Label: "玄铁甲·战损", Appearance: "破损玄铁甲", DeriveMode: "state_variant", SourceLookID: "lk1", LockBaseRef: true},
				{ID: "lk1", Label: "玄铁甲", Appearance: "完好玄铁甲", DeriveMode: "lock_face", SourceLookID: "lk0", LockBaseRef: true},
				{ID: "lk2", Label: "青衫戴面具", Appearance: "青衫配青铜面具", DeriveMode: "lock_outfit", SourceLookID: "lk0", LockBaseRef: true},
				{ID: "lk_indep", Label: "完全易容", Appearance: "络腮胡壮汉", DeriveMode: "independent", LockBaseRef: false},
			},
		}},
	}
	units, total, _ := planAssetKitBatchGen(kit, assetKitBatchGenReq{
		Items:             []assetKitBatchGenTarget{{Kind: "character", ItemID: "c1"}},
		IncludeExtraLooks: true,
	})
	if len(units) != 1 || total != 5 || len(units[0].stepWaves) != 3 {
		t.Fatalf("expected 3 DAG waves for 5 looks, got total=%d waves=%d", total, len(units[0].stepWaves))
	}
	// Wave 2 must be lk3 (depends on lk1 in Wave 1 which depends on lk0 in Wave 0)
	if len(units[0].stepWaves[2]) != 1 || units[0].stepWaves[2][0].lookID != "lk3" || units[0].stepWaves[2][0].sourceLookID != "lk1" {
		t.Fatalf("expected lk3 in wave 2 depending on lk1, got %+v", units[0].stepWaves[2])
	}

	// 3. Cycle guard must not hang or drop looks
	cyclic := []NovelCharacterLook{
		{ID: "a", Label: "A", DeriveMode: "lock_face", SourceLookID: "b", LockBaseRef: true},
		{ID: "b", Label: "B", DeriveMode: "lock_face", SourceLookID: "a", LockBaseRef: true},
	}
	cw := orderLooksTopologically(cyclic)
	flatCnt := 0
	for _, w := range cw {
		flatCnt += len(w)
	}
	if flatCnt != 2 {
		t.Fatalf("expected cycle guard to preserve all 2 looks, got %d", flatCnt)
	}

	// 4. executeNovelAssetImage preview honors deriveMode semantics
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	prevOutfit, err := srv.executeNovelAssetImage(t.Context(), novelAssetImageReq{
		Kind: "character", Name: "林遥", LookLabel: "戴面具", Description: "青衫戴面具",
		BaseRefPath: "/tmp/base.png", LockBaseRef: true, DeriveMode: "lock_outfit", PreviewOnly: true,
	})
	if err != nil || prevOutfit["deriveMode"] != "lock_outfit" || prevOutfit["lockBaseRef"] != true || !strings.Contains(asString(prevOutfit["theme"]), "相同的体型与全身服饰") {
		t.Fatalf("unexpected lock_outfit preview: err=%v res=%+v", err, prevOutfit)
	}
	prevAge, err := srv.executeNovelAssetImage(t.Context(), novelAssetImageReq{
		Kind: "character", Name: "林遥", LookLabel: "中年期", Description: "中年蓄须青衫",
		BaseRefPath: "/tmp/base.png", LockBaseRef: true, DeriveMode: "age_shift", PreviewOnly: true,
	})
	if err != nil || prevAge["deriveMode"] != "age_shift" || !strings.Contains(asString(prevAge["theme"]), "不同年龄段") {
		t.Fatalf("unexpected age_shift preview: err=%v res=%+v", err, prevAge)
	}
	prevIndep, err := srv.executeNovelAssetImage(t.Context(), novelAssetImageReq{
		Kind: "character", Name: "林遥", LookLabel: "完全易容", Description: "络腮胡大汉",
		BaseRefPath: "/tmp/base.png", LockBaseRef: false, DeriveMode: "independent", PreviewOnly: true,
	})
	if err != nil || prevIndep["deriveMode"] != "independent" || prevIndep["lockBaseRef"] != false {
		t.Fatalf("unexpected independent preview: err=%v res=%+v", err, prevIndep)
	}

	prevBase, err := srv.executeNovelAssetImage(t.Context(), novelAssetImageReq{
		Kind: "character", Name: "林遥", LookLabel: "基准素模", Age: "12岁、20岁", IsBaseModel: true, BaseRole: "master",
		Description: "青年男子，剑眉星目，穿青色道袍佩剑",
		BaseRefPath: "/tmp/base.png", LockBaseRef: true, DeriveMode: "lock_face",
		LookContrast: "黑袍战损：满身血污黑色长袍", PreviewOnly: true,
	})
	if err != nil {
		t.Fatalf("master base model preview failed: %v", err)
	}
	baseTheme := asString(prevBase["theme"])
	if prevBase["lockBaseRef"] != false || asString(prevBase["layout"]) != "" || !strings.Contains(baseTheme, "12岁、20岁") || !strings.Contains(baseTheme, "严禁三视图") || !strings.Contains(baseTheme, "漫画跨年龄段造型硬性要求") || !strings.Contains(baseTheme, "头身比与头肩比") || !strings.Contains(baseTheme, "眼睛大小与三庭比例") || !strings.Contains(baseTheme, "发型与发际线必须随年龄演进") || !strings.Contains(baseTheme, "纯白色素面圆领短袖T恤") || !strings.Contains(baseTheme, "浅灰色素面平角短裤") || strings.Contains(baseTheme, "同角色其他造型对照") {
		t.Fatalf("unexpected master base model preview: theme=%q res=%+v", baseTheme, prevBase)
	}

	prevAgeBase, err := srv.executeNovelAssetImage(t.Context(), novelAssetImageReq{
		Kind: "character", Name: "林遥", LookLabel: "年龄素模 · 20岁", Age: "20岁", IsBaseModel: true, BaseRole: "age",
		Description: "二十岁青年，剑眉星目",
		BaseRefPath: "/tmp/master.png", LockBaseRef: true, DeriveMode: "age_shift",
		PreviewOnly: true,
	})
	if err != nil {
		t.Fatalf("age base model preview failed: %v", err)
	}
	ageTheme := asString(prevAgeBase["theme"])
	if prevAgeBase["lockBaseRef"] != true || prevAgeBase["layout"] != "IP-002" || prevAgeBase["mode"] != "graphic-text" || prevAgeBase["ratio"] != "16:9" || !strings.Contains(ageTheme, "20岁") || !strings.Contains(ageTheme, "四视图（正面、左侧、背面、右侧）") || strings.Contains(ageTheme, "严禁三视图") || !strings.Contains(ageTheme, "全龄基准素模") {
		t.Fatalf("unexpected age base model preview: theme=%q res=%+v", ageTheme, prevAgeBase)
	}

	// 5. Case A: Single real look -> NO base model (#747)
	single := NovelCharacter{
		ID:           "c_single",
		Name:         "配角甲",
		BaseFeatures: "普通青年",
		Looks:        []NovelCharacterLook{{ID: "lk_only", Label: "常服", Appearance: "灰布衣"}},
	}
	ensureCharacterBaseModelLook(&single, "FD-010")
	if len(single.Looks) != 1 || single.Looks[0].IsBaseModel {
		t.Fatalf("expected single real look to have NO base model, got %+v", single.Looks)
	}

	// 6. Case B: 2+ real looks in SAME age -> 1 single age base model, NO master base model (#747)
	sameAge := NovelCharacter{
		ID:           "c_same_age",
		Name:         "韩立",
		BaseFeatures: "青年修士，面容清冷",
		Looks: []NovelCharacterLook{
			{ID: "lk_a", Label: "荒漠行装", Appearance: "灰布斗篷"},
			{ID: "lk_b", Label: "青衫长袍", Appearance: "青色长袍"},
		},
	}
	if !ensureCharacterBaseModelLook(&sameAge, "FD-010") {
		t.Fatalf("expected ensureCharacterBaseModelLook to insert age base model for 2 same-age looks")
	}
	if len(sameAge.Looks) != 3 || !sameAge.Looks[0].IsBaseModel || sameAge.Looks[0].BaseRole != "age" || sameAge.ActiveLookID != "lk_a" {
		t.Fatalf("unexpected same-age looks: active=%q looks=%+v", sameAge.ActiveLookID, sameAge.Looks)
	}
	if sameAge.Looks[1].SourceLookID != sameAge.Looks[0].ID || sameAge.Looks[2].SourceLookID != sameAge.Looks[0].ID {
		t.Fatalf("expected real looks to point to age base model %q, got %+v", sameAge.Looks[0].ID, sameAge.Looks)
	}

	// 7. Case C: Multi-age looks -> Wave 0 master -> Wave 1 age bases -> Wave 2 outfits (#747)
	multiAge := NovelCharacter{
		ID:           "c_multi_age",
		Name:         "安妤",
		BaseFeatures: "清冷少女至青年长公主，鹅蛋脸杏眼",
		Looks: []NovelCharacterLook{
			{ID: "lk_12_a", Label: "十二岁寝衣", Appearance: "素白寝衣"},
			{ID: "lk_12_b", Label: "十二岁宫装", Appearance: "素色宫装"},
			{ID: "lk_20_a", Label: "二十岁朝服", Appearance: "端肃朝服"},
			{ID: "lk_20_b", Label: "二十岁常服", Appearance: "清雅常服"},
		},
	}
	if !ensureCharacterBaseModelLook(&multiAge, "FD-010") {
		t.Fatalf("expected ensureCharacterBaseModelLook to build 3-tier hierarchy")
	}
	if len(multiAge.Looks) != 7 {
		t.Fatalf("expected 1 master + 2 age bases + 4 outfits = 7 looks, got %d: %+v", len(multiAge.Looks), multiAge.Looks)
	}
	master := multiAge.Looks[0]
	age12 := multiAge.Looks[1]
	age20 := multiAge.Looks[2]
	if master.BaseRole != "master" || (master.Age != "12岁、20岁" && master.Age != "十二岁、二十岁") || master.SourceLookID != "" || master.DeriveMode != "independent" {
		t.Fatalf("unexpected master base model: %+v", master)
	}
	if age12.BaseRole != "age" || age12.SourceLookID != master.ID || age12.DeriveMode != "age_shift" || !age12.LockBaseRef {
		t.Fatalf("unexpected age12 base model: %+v", age12)
	}
	if age20.BaseRole != "age" || age20.SourceLookID != master.ID || age20.DeriveMode != "age_shift" || !age20.LockBaseRef {
		t.Fatalf("unexpected age20 base model: %+v", age20)
	}
	if multiAge.Looks[3].SourceLookID != age12.ID || multiAge.Looks[4].SourceLookID != age12.ID || multiAge.Looks[5].SourceLookID != age20.ID || multiAge.Looks[6].SourceLookID != age20.ID {
		t.Fatalf("expected outfits to reference their matching age base models, got %+v", multiAge.Looks[3:])
	}
	waves := orderLooksTopologically(multiAge.Looks)
	if len(waves) != 3 || len(waves[0]) != 1 || waves[0][0] != 0 || len(waves[1]) != 2 || len(waves[2]) != 4 {
		t.Fatalf("expected exact 3-wave order [[0] [1 2] [3 4 5 6]], got %+v", waves)
	}
}

func TestExtractCharVisualExcerptsMultipleMentions(t *testing.T) {
	body := strings.Join([]string{
		"第一章开始，韩立迈步走入青石巷，身形清瘦，面色蜡黄，一头黑发以木簪束起。",
		strings.Repeat("无关过场对话与赶路描写。", 25),
		"众人停在茶棚下。韩立腰间悬着一只淡青色储物袋，外罩青灰粗麻长衫，脚穿旧布靴。",
		strings.Repeat("继续商议路径与天色。", 25),
		"夜色深沉，韩立披上黑色斗篷，戴上青铜面具，只露出一双冷静的眼眸。",
	}, "\n")
	ex := extractCharVisualExcerpts(body, []string{"韩立"}, 6, 1800)
	if len(ex) < 3 {
		t.Fatalf("expected at least 3 distinct excerpts, got %d: %+v", len(ex), ex)
	}
	joined := strings.Join(ex, "\n")
	for _, want := range []string{"木簪", "粗麻长衫", "青铜面具"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected excerpt set to contain %q, got:\n%s", want, joined)
		}
	}
}

func TestBuildChapterContextForChar(t *testing.T) {
	shortBody := "大华末年深冬，破败清河宫寒风呼啸，廊下残灯摇曳。\n安妤坐在矮榻上，穿一袭素白细麻寝衣，神情沉静。\n宫门外火光闪烁，铁甲声逼近。"
	gotShort, scShort := buildChapterContextForChar(shortBody, []string{"安妤"})
	if gotShort != shortBody || scShort <= 0 {
		t.Fatalf("expected full short chapter verbatim with positive score, got score=%d text=%q", scShort, gotShort)
	}

	longBody := "开篇交代残破深宫与冷冽气氛。\n" + strings.Repeat("朝堂权谋议论与环境铺垫。", 320) + "\n尾声时安妤换上素青宫装，乌发高髻以素银小冠束紧，静立帘后。"
	gotLong, _ := buildChapterContextForChar(longBody, []string{"安妤"})
	if !strings.Contains(gotLong, "开篇交代残破深宫与冷冽气氛") || !strings.Contains(gotLong, "素银小冠") {
		t.Fatalf("expected long chapter context to preserve both opening scene and late costume change, got len=%d", len([]rune(gotLong)))
	}

	if gotMiss, _ := buildChapterContextForChar("完全没有提到目标角色的章节。", []string{"安妤"}); gotMiss != "" {
		t.Fatalf("expected empty context when character absent, got %q", gotMiss)
	}
}

func TestCollectRescanChapterEvidencesScopeAndAdaptationDir(t *testing.T) {
	proj := t.TempDir()
	origDir := filepath.Join(proj, novelStudioOriginalsDir, novelStudioDefaultVolumeDir)
	adaptDir := filepath.Join(proj, novelStudioAdaptationsDir, novelStudioDefaultAdaptation)
	if err := os.MkdirAll(origDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(adaptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ch1Key := novelStudioDefaultVolumeDir + "/0001-护国长公主.md"
	ch2Key := novelStudioDefaultVolumeDir + "/0002-十年后成年.md"
	if err := os.WriteFile(filepath.Join(origDir, "0001-护国长公主.md"), []byte("# 护国长公主\n\n十二岁那年，安妤成为护国长公主垂帘听政。"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(origDir, "0002-十年后成年.md"), []byte("# 十年后\n\n十年后安妤已步入成年期，身着玄金大袖朝服登殿。"), 0o644); err != nil {
		t.Fatal(err)
	}
	adaptContent := "---\nsourceKey: " + ch1Key + "\n---\n## 场1 内 · 清河宫 · 血夜\n人物：\n安妤（我；十二岁少女，素色寝衣）\n\n## 场2 内 · 正殿 · 三日后\n人物：\n安妤（我；十二岁少女，素色宫装垂帘听政）\n"
	if err := os.WriteFile(filepath.Join(adaptDir, "0001-护国长公主.md"), []byte(adaptContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. scope=linked with ch1 only: MUST read 02-改写稿 (not non-existent "adaptations") and MUST NOT leak into ch2!
	evs, _, scanned, adaptHits, _, _ := collectRescanChapterEvidences(proj, "", "adaptation_first", "linked", []string{"安妤"}, []string{ch1Key})
	if scanned != 1 || len(evs) != 1 || adaptHits != 1 {
		t.Fatalf("expected 1 scanned/evidence/adaptHit for linked ch1, got scanned=%d len=%d adaptHits=%d", scanned, len(evs), adaptHits)
	}
	if !strings.Contains(evs[0].content, "素色寝衣") || !strings.Contains(evs[0].content, "素色宫装") {
		t.Fatalf("expected adaptation content with both ch1 looks, got: %s", evs[0].content)
	}
	if strings.Contains(evs[0].content, "成年期") {
		t.Fatalf("unexpected ch2 adult leak in linked ch1 rescan")
	}

	// 2. scope=full_book explicitly opts into scanning both chapters.
	evsFull, _, scannedFull, adaptHitsFull, _, _ := collectRescanChapterEvidences(proj, "", "adaptation_first", "full_book", []string{"安妤"}, []string{ch1Key})
	if scannedFull != 2 || len(evsFull) != 2 || adaptHitsFull != 1 {
		t.Fatalf("expected 2 scanned/evidences (1 adapted) for full_book, got scanned=%d len=%d adaptHits=%d", scannedFull, len(evsFull), adaptHitsFull)
	}
	_ = ch2Key
}

func TestExtractScriptCastWardrobesAndNoSpuriousAgeShift(t *testing.T) {
	script := strings.Join([]string{
		"## 场1 内 · 清河宫 · 血夜",
		"人物：",
		"安妤（我；十二岁少女，素白细麻寝衣，外披月白薄氅）",
		"任雁行（十五岁少年，明光铠沾血）",
		"场景：破败宫门外火光晃动。",
		"## 场2 内 · 清河宫正殿 · 三日后",
		"人物：",
		"安妤（我；十二岁少女，素色宫装，浅青灰长褙子，乌发高髻）",
		"光霁（八岁幼童，明黄旧袍）",
		"场景：正殿残破，晨光斜照。",
	}, "\n")
	ws := extractScriptCastWardrobes("ch1", "护国长公主", script, []string{"安妤"})
	if len(ws) != 2 {
		t.Fatalf("expected 2 distinct script wardrobe entries for 安妤, got %d: %+v", len(ws), ws)
	}
	if !strings.Contains(ws[0].Description, "寝衣") || !strings.Contains(ws[1].Description, "宫装") {
		t.Fatalf("expected 寝衣 and 宫装 entries, got %+v", ws)
	}
	if strings.Contains(ws[0].Description, "我；") {
		t.Fatalf("expected leading 我； stripped from wardrobe description, got %q", ws[0].Description)
	}
	if got := inferLookDeriveMode("素色宫装（十二岁宫乱时）", "", "十二岁少女"); got != "lock_face" {
		t.Fatalf("expected same-age baseline look with 十二岁 to be lock_face (not age_shift), got %q", got)
	}
}

func TestScriptVisualLineArtDirectorPatch(t *testing.T) {
	src := strings.Join([]string{
		"## 场1 内 · 清河宫 · 深夜",
		"人物：",
		"安妤（我；素色寝衣）",
		"任雁行（明光铠）",
		"场景：大殿昏暗，烛火摇曳。",
		"[画面] 安妤抬头看帘外。",
		"[旁白] 我站在珠帘后，没有说话。",
		"任雁行：公主，该议事了。",
		"[SFX] 帘幕轻晃。",
	}, "\n")
	lines, items := extractScriptVisualLines(src)
	if len(items) != 4 || items[0].Kind != "人物" || items[1].Kind != "人物" || items[2].Kind != "场景" || items[3].Kind != "画面" {
		t.Fatalf("expected 4 visual lines (2 cast + scene + frame), got %+v", items)
	}
	out := applyScriptVisualUpdates(lines, items, map[int]string{
		items[0].LineIdx: "安妤（我；素冷月白细麻寝衣外披薄氅，松髻斜插素银小簪）",
		items[1].LineIdx: "任雁行（略宽大的旧银灰明光铠，素布发带沾烟灰）",
		items[2].LineIdx: "场景：幽暗宫殿内珠帘垂落，素冷烛光斜照青砖。",
		items[3].LineIdx: "安妤隔着珠帘微抬下颌望向殿门。",
	})
	for _, want := range []string{
		"安妤（我；素冷月白细麻寝衣外披薄氅，松髻斜插素银小簪）",
		"任雁行（略宽大的旧银灰明光铠，素布发带沾烟灰）",
		"场景：幽暗宫殿内珠帘垂落，素冷烛光斜照青砖。",
		"[画面] 安妤隔着珠帘微抬下颌望向殿门。",
		"[旁白] 我站在珠帘后，没有说话。",
		"任雁行：公主，该议事了。",
		"[SFX] 帘幕轻晃。",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in output:\n%s", want, out)
		}
	}
}

func TestAssetKitProtectSharedFile(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	kit := &AssetKit{ID: "kit_shared"}
	file, err := stageAssetKitImage(kit.ID, "test", "data:image/png;base64,"+base64.StdEncoding.EncodeToString(tinyPNG(t)))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"image": file})
	if err := s.DB.PutDoc(&store.Doc{Kind: "canvas", ID: "canvas-test", Data: raw}); err != nil {
		t.Fatal(err)
	}
	s.removeUnusedKitFiles(kit, map[string]bool{file: true})
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
}

func TestBuildCleanCharacterDigestAndSanitizeChatRefine(t *testing.T) {
	ch := &NovelCharacter{
		ID:           "char_1",
		Name:         "林远",
		Aliases:      []string{"小远"},
		RoleTag:      "少年校尉",
		BaseFeatures: "剑眉星目，轮廓清朗",
		ActiveLookID: "look_a",
		RefSpecs:     []generateItemRef{{Path: "data:image/png;base64,HUGE_NOISE"}},
		Looks: []NovelCharacterLook{
			{
				ID:          "look_a",
				Label:       "常服校尉",
				Age:         "18岁",
				Identity:    "校尉",
				OutfitScene: "军营巡视",
				Appearance:  "玄色窄袖劲装",
				RefSpecs:    []generateItemRef{{Path: "/abs/path/a.png"}},
			},
			{
				ID:          "look_b",
				Label:       "战甲披挂",
				Age:         "18岁",
				Identity:    "先锋校尉",
				OutfitScene: "城门守战",
				Appearance:  "暗铁鳞甲",
			},
		},
	}

	digest := buildCleanCharacterDigest(ch)
	if _, hasRef := digest["refSpecs"]; hasRef {
		t.Fatalf("digest must not include top-level refSpecs")
	}
	looks := digest["looks"].([]map[string]any)
	if len(looks) != 2 {
		t.Fatalf("expected 2 looks, got %d", len(looks))
	}
	if _, hasRef := looks[0]["refSpecs"]; hasRef {
		t.Fatalf("look digest must not include raw refSpecs")
	}
	if looks[0]["hasImage"] != true || looks[1]["hasImage"] != false {
		t.Fatalf("unexpected hasImage flags: %#v / %#v", looks[0]["hasImage"], looks[1]["hasImage"])
	}

	rawOut := map[string]any{
		"changes": []any{
			map[string]any{"scope": "character", "field": "roleTag", "value": "边军少年校尉", "reason": "强化身份"},
			map[string]any{"scope": "character", "field": "refSpecs", "value": "bad"},
			map[string]any{"scope": "look", "lookId": "战甲披挂", "field": "appearance", "value": "玄铁鳞甲配护颈"},
			map[string]any{"scope": "look", "lookId": "nonexistent_id", "field": "outfitScene", "value": "夜巡"},
			map[string]any{"scope": "look", "lookId": "look_a", "field": "deriveMode", "value": "invalid_mode"},
			map[string]any{"scope": "look", "lookId": "look_a", "field": "deriveMode", "value": "state_variant"},
		},
		"newLooks": []any{
			map[string]any{"label": "雨夜负伤", "appearance": "玄色劲装肩头裂口带血", "deriveMode": "state_variant"},
			map[string]any{"label": "空白无效", "appearance": "   "},
		},
	}
	changes, newLooks := sanitizeChatRefineOutput(rawOut, ch, "look_a")
	if len(changes) != 4 {
		t.Fatalf("expected 4 sanitized changes, got %d: %#v", len(changes), changes)
	}
	if changes[1]["lookId"] != "look_b" {
		t.Fatalf("expected look label to resolve to look_b, got %#v", changes[1]["lookId"])
	}
	if changes[2]["lookId"] != "look_a" {
		t.Fatalf("expected unknown lookId to fall back to targetLookID look_a, got %#v", changes[2]["lookId"])
	}
	if changes[3]["value"] != "state_variant" {
		t.Fatalf("expected valid deriveMode state_variant, got %#v", changes[3]["value"])
	}
	if len(newLooks) != 1 || newLooks[0]["label"] != "雨夜负伤" {
		t.Fatalf("expected 1 sanitized newLook, got %#v", newLooks)
	}
}

func TestCanonicalizeAgeKeyAndInferLookAgeKey(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"十二岁", "12岁"},
		{"12 岁", "12岁"},
		{"三十余岁", "30余岁"},
		{"三十多岁", "30余岁"},
		{"30来岁", "30余岁"},
		{"二十岁出头", "20岁出头"},
		{"少年时期", "少年"},
		{"中年将领", "中年"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := canonicalizeAgeKey(tc.in); got != tc.want {
			t.Fatalf("canonicalizeAgeKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Ignore creature scale comparison ("与成人对比") when falling back to Appearance.
	if got := inferLookAgeKey(NovelCharacterLook{Label: "巨狼", Appearance: "与成人对比肩高三米，灰黑皮毛"}); got != "" {
		t.Fatalf("expected empty age for creature comparison text, got %q", got)
	}
	if got := inferLookAgeKey(NovelCharacterLook{Label: "巡城常服", Appearance: "中国古代末年，三十余岁武将，身形挺拔"}); got != "30余岁" {
		t.Fatalf("expected 30余岁 from appearance fallback, got %q", got)
	}
	if got := inferLookAgeKey(NovelCharacterLook{Label: "常服", Identity: "中年掌柜"}); got != "中年" {
		t.Fatalf("expected 中年 from identity fallback, got %q", got)
	}

	// Synonymous ages ("12岁" vs "十二岁") must stay in 1 age bucket (no spurious master base model).
	ch := &NovelCharacter{
		ID:   "c_same_age",
		Name: "测试角",
		Looks: []NovelCharacterLook{
			{ID: "l1", Label: "常服", Age: "12岁", Appearance: "月白上襦"},
			{ID: "l2", Label: "礼服", Age: "十二岁", Appearance: "浅青长裙"},
		},
	}
	ensureCharacterBaseModelLook(ch, "")
	var masters, ages int
	for _, lk := range ch.Looks {
		if !isBaseModelLook(lk) {
			continue
		}
		if effectiveBaseRole(lk) == "master" {
			masters++
		} else {
			ages++
		}
	}
	if masters != 0 || ages != 1 {
		t.Fatalf("expected 0 master and 1 age base for synonymous 12岁/十二岁, got masters=%d ages=%d", masters, ages)
	}
}

func TestBaseModelPromptsEnforceComicAgingProportions(t *testing.T) {
	s := &Server{}
	masterRes, err := s.executeNovelAssetImage(context.Background(), novelAssetImageReq{
		Kind:        "character",
		ID:          "char_age_test",
		Name:        "周明",
		RoleTag:     "主角",
		LookLabel:   "基准素模",
		IsBaseModel: true,
		BaseRole:    "master",
		Age:         "8岁、15岁、25岁",
		BaseAge:     "8岁、15岁、25岁",
		Description: "黑发深褐瞳，右眉尾小痣",
		PreviewOnly: true,
	})
	if err != nil {
		t.Fatalf("master preview failed: %v", err)
	}
	masterTheme := asString(masterRes["theme"])
	for _, want := range []string{"头身比与头肩比", "眼睛大小与三庭比例", "发型与发际线必须随年龄演进", "严禁三视图"} {
		if !strings.Contains(masterTheme, want) {
			t.Fatalf("master prompt missing %q: %s", want, masterTheme)
		}
	}
	if strings.Contains(masterTheme, "不能突然改变发色、核心五官比例、发际线") {
		t.Fatalf("master prompt still contains contradictory wording: %s", masterTheme)
	}

	ageRes, err := s.executeNovelAssetImage(context.Background(), novelAssetImageReq{
		Kind:        "character",
		ID:          "char_age_test",
		Name:        "周明",
		RoleTag:     "主角",
		LookLabel:   "年龄素模 · 15岁",
		IsBaseModel: true,
		BaseRole:    "age",
		Age:         "15岁",
		BaseAge:     "15岁",
		BaseRefPath: "/fake/master.png",
		LockBaseRef: true,
		Description: "少年期正视图",
		PreviewOnly: true,
	})
	if err != nil {
		t.Fatalf("age preview failed: %v", err)
	}
	ageTheme := asString(ageRes["theme"])
	for _, want := range []string{"头身比与头肩比", "眼睛相对大小与三庭比例", "发型成熟度", "四视图（正面、左侧、背面、右侧）"} {
		if !strings.Contains(ageTheme, want) {
			t.Fatalf("age prompt missing %q: %s", want, ageTheme)
		}
	}
	if strings.Contains(ageTheme, "严禁三视图") {
		t.Fatalf("age prompt should no longer forbid multi-view: %s", ageTheme)
	}
}

func TestPlanBatchGenSkipsExistingUpstreamBaseWhenRedrawingChild(t *testing.T) {
	skipFalse := false
	masterLook := NovelCharacterLook{
		ID:          "master",
		Label:       "基准素模",
		IsBaseModel: true,
		BaseRole:    "master",
		RefSpecs:    []generateItemRef{{Path: "/fake/master.png"}},
	}
	masterLook.NeedsUpdate = true // Even if marked needsUpdate, existing image must NOT be redrawn unless selected.
	ageLook := NovelCharacterLook{
		ID:           "age_15",
		Label:        "年龄素模 · 15岁",
		Age:          "15岁",
		IsBaseModel:  true,
		BaseRole:     "age",
		SourceLookID: "master",
		RefSpecs:     []generateItemRef{{Path: "/fake/age15.png"}},
	}
	ageLook.NeedsUpdate = true
	kit := &AssetKit{
		ID: "kit_test_dep",
		Characters: []NovelCharacter{
			{
				ID:   "char_dep",
				Name: "苏清",
				Looks: []NovelCharacterLook{
					masterLook,
					ageLook,
					{
						ID:           "formal_15",
						Label:        "15岁常服",
						Age:          "15岁",
						DeriveMode:   "lock_face",
						SourceLookID: "age_15",
						LockBaseRef:  true,
						RefSpecs:     []generateItemRef{{Path: "/fake/formal15.png"}},
					},
				},
			},
		},
	}
	units, totalImgs, skipped := planAssetKitBatchGen(kit, assetKitBatchGenReq{
		Items:             []assetKitBatchGenTarget{{Kind: "character", ItemID: "char_dep", LookID: "formal_15"}},
		SkipExisting:      &skipFalse,
		IncludeExtraLooks: true,
	})
	if totalImgs != 1 || len(units) != 1 || len(units[0].steps) != 1 || units[0].steps[0].lookID != "formal_15" {
		t.Fatalf("expected ONLY formal_15 to be redrawn, got totalImgs=%d skipped=%d units=%+v", totalImgs, skipped, units)
	}
	if skipped != 1 {
		t.Fatalf("expected age_15 to be skipped without recursing to master, got skipped=%d", skipped)
	}

	// If age_15 has NO image, it IS pulled in, while existing master stays skipped.
	kit.Characters[0].Looks[1].RefSpecs = nil
	units2, totalImgs2, _ := planAssetKitBatchGen(kit, assetKitBatchGenReq{
		Items:             []assetKitBatchGenTarget{{Kind: "character", ItemID: "char_dep", LookID: "formal_15"}},
		SkipExisting:      &skipFalse,
		IncludeExtraLooks: true,
	})
	if totalImgs2 != 2 || len(units2) != 1 || len(units2[0].steps) != 2 {
		t.Fatalf("expected age_15 + formal_15 (skipping existing master), got totalImgs=%d units=%+v", totalImgs2, units2)
	}
	if units2[0].steps[0].layout != "IP-002" || units2[0].steps[0].lookID != "age_15" || units2[0].steps[1].lookID != "formal_15" {
		t.Fatalf("unexpected wave order: %+v", units2[0].steps)
	}
}
