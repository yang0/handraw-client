package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestReaderLookHistory(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	dir := t.TempDir()
	h := s.Handler()
	kit := &AssetKit{ID: "kit_reader", Name: "阅读", Characters: []NovelCharacter{{ID: "c", Name: "小林", Looks: []NovelCharacterLook{{ID: "day", Label: "常服"}, {ID: "base", Label: "年龄素模", IsBaseModel: true}}}}}
	if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
		t.Fatal(err)
	}
	if err := saveNovelStudioManifest(dir, &NovelStudioManifest{AssetKitID: kit.ID}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, novelStudioOriginalsDir)
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("小林出门。"), 0644); err != nil {
		t.Fatal(err)
	}
	req := map[string]any{"dir": dir, "chapter": "a.md", "kitId": kit.ID, "characterId": "c", "lookId": "day", "scene": "第一场", "anchor": "1", "line": 1, "text": "小林出门。"}
	for _, id := range []string{"day", "base", "missing", ""} {
		req["lookId"] = id
		rr := doReq(t, h, s.Token, "PUT", "/api/novel-studio/chapter/reader-look", req)
		if (rr.Code == 200) != (id == "day" || id == "") {
			t.Fatalf("%s: %d %s", id, rr.Code, rr.Body.String())
		}
	}
	rr := doReq(t, h, s.Token, "GET", "/api/novel-studio/chapter/read?dir="+urlQueryEscape(dir)+"&key=a.md", nil)
	var result struct {
		ReaderLooks []readerLookEdit
		Original    string
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &result); err != nil || len(result.ReaderLooks) != 2 || result.ReaderLooks[0].LookID != "day" || result.ReaderLooks[0].UpdatedAt == "" || result.ReaderLooks[1].LookID != "" || result.Original != "小林出门。" {
		t.Fatal(rr.Body.String())
	}
	if other, err := readReaderLooks(dir, "b.md"); err != nil || len(other) != 0 {
		t.Fatal("chapter leakage")
	}
}
