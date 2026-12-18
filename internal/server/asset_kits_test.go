package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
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
