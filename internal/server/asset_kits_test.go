package server

import (
	"archive/zip"
	"bytes"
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

func TestAssetKitLifecycleAndTrashProtection(t *testing.T) {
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
	_ = json.Unmarshal(rrNewLook.Body.Bytes(), &kitRes)
	if len(kitRes.Kit.Characters[0].Looks) != 2 || kitRes.Kit.Characters[0].Looks[1].StyleID != "AN-008" {
		t.Fatalf("expected 2 looks with second style AN-008, got %+v", kitRes.Kit.Characters[0].Looks)
	}

	// 4. Switch kit default style without clearing refs -> untagged previous look inherits FH-031.
	rrSw := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/switch-style", map[string]any{
		"styleId":   "FD-020",
		"clearRefs": false,
	})
	if rrSw.Code != http.StatusOK {
		t.Fatalf("switch-style failed: %d %s", rrSw.Code, rrSw.Body.String())
	}
	_ = json.Unmarshal(rrSw.Body.Bytes(), &kitRes)
	if kitRes.Kit.DefaultStyleID != "FD-020" || len(kitRes.Kit.Characters[0].Looks) != 2 || kitRes.Kit.Characters[0].Looks[0].StyleID != "FH-031" {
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

	// 7. Soft delete character -> goes to trash + tombstone, physical file stays intact!
	// First clear coverImage so the staged file is only referenced by the deleted character.
	_ = doReq(t, h, srv.Token, "POST", "/api/asset-kits", map[string]any{
		"id":         kitID,
		"coverImage": "",
	})
	rrSoft := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items/delete", map[string]any{
		"kind":   "character",
		"itemId": "char_linwan",
	})
	if rrSoft.Code != http.StatusOK {
		t.Fatalf("soft delete failed: %d %s", rrSoft.Code, rrSoft.Body.String())
	}
	_ = json.Unmarshal(rrSoft.Body.Bytes(), &kitRes)
	if len(kitRes.Kit.Characters) != 0 || len(kitRes.Kit.Trash) != 1 || len(kitRes.Kit.Tombstones.Characters) == 0 {
		t.Fatalf("expected 0 active chars, 1 trash, tombstone set: %+v", kitRes.Kit)
	}
	if _, err := os.Stat(stagedPath); err != nil {
		t.Fatalf("physical image file should remain after soft delete: %v", err)
	}
	trashID := kitRes.Kit.Trash[0].ID

	// 8. Restore from trash -> character back, tombstone cleared.
	rrRest := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/trash/restore", map[string]any{
		"trashId": trashID,
	})
	if rrRest.Code != http.StatusOK {
		t.Fatalf("restore failed: %d %s", rrRest.Code, rrRest.Body.String())
	}
	var restRes struct {
		Kit AssetKit `json:"kit"`
	}
	_ = json.Unmarshal(rrRest.Body.Bytes(), &restRes)
	if len(restRes.Kit.Characters) != 1 || len(restRes.Kit.Trash) != 0 || len(restRes.Kit.Tombstones.Characters) != 0 {
		t.Fatalf("expected restored char and cleared tombstone: %+v", restRes.Kit)
	}

	// 9. Soft delete again and empty trash -> physical file removed.
	_ = doReq(t, h, srv.Token, "POST", "/api/asset-kits", map[string]any{"id": kitID, "coverImage": "/nonexistent/other.png"})
	_ = doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/items/delete", map[string]any{
		"kind":   "character",
		"itemId": "char_linwan",
	})
	rrEmpty := doReq(t, h, srv.Token, "POST", "/api/asset-kits/"+kitID+"/trash/empty", map[string]any{})
	if rrEmpty.Code != http.StatusOK {
		t.Fatalf("empty trash failed: %d %s", rrEmpty.Code, rrEmpty.Body.String())
	}
	var emptyRes struct {
		Purged       int `json:"purged"`
		RemovedFiles int `json:"removedFiles"`
	}
	_ = json.Unmarshal(rrEmpty.Body.Bytes(), &emptyRes)
	if emptyRes.Purged != 1 || emptyRes.RemovedFiles < 1 {
		t.Fatalf("expected purged=1 removedFiles>=1, got %+v", emptyRes)
	}
	if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
		t.Fatalf("expected staged file removed after emptying trash, err=%v", err)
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
	if err != nil || proj.AssetKitID == "" || len(proj.Vault.Characters) != 1 || len(proj.DeletedCharacters) != 1 {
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
	if len(impRes.Kit.Characters) != 1 || impRes.Kit.Characters[0].Name != "保留角色" || len(impRes.Kit.Trash) != 0 {
		t.Fatalf("expected 1 active char and 0 trash after import: %+v", impRes.Kit)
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
}
