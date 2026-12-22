package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAssetDialogueStatus(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	chars := []NovelCharacter{
		{ID: "a", Name: "小林", Aliases: []string{"渡船人"}},
		{ID: "b", Name: "小雨", Aliases: []string{"殿下"}},
		{ID: "c", Name: "小青", Aliases: []string{"殿下"}},
		{ID: "d", Name: "小白", VoicePrompt: "明亮", ChapterKeys: []string{"missing"}},
	}
	check := func(body map[string]any, want ...string) {
		t.Helper()
		rr := doReq(t, h, s.Token, "POST", "/api/asset-kits/dialogue-status", body)
		var res struct {
			Statuses map[string]string `json:"statuses"`
		}
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &res) != nil {
			t.Fatalf("%d %s", rr.Code, rr.Body.String())
		}
		for i, expected := range want {
			if res.Statuses[chars[i].ID] != expected {
				t.Fatalf("character %d: expected %s, got %v", i, expected, res.Statuses)
			}
		}
	}
	check(map[string]any{"characters": chars, "text": "[画面] 小雨握着伞。\n[旁白] 小雨说：“下雨了。”\n[对白] 渡船人（低声）：收船了。\n[SFX] 小青：哗。\n---HANDOFF---\n小白：再见。"}, "spoken", "silent", "silent", "silent")
	check(map[string]any{"characters": chars, "text": "[画面] 夜色\n殿下：快走。"}, "silent", "unknown", "unknown", "silent")
	check(map[string]any{"characters": chars, "text": ""}, "unknown", "unknown", "unknown", "unknown")
	kit, err := s.saveAssetKitDocUnlocked(&AssetKit{Name: "测试", Characters: chars})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	req := map[string]any{"kitId": kit.ID, "dir": dir}
	check(req, "unknown", "unknown", "unknown", "unknown")
	if err := saveNovelStudioManifest(dir, &NovelStudioManifest{Title: "舟", AssetKitID: kit.ID}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, novelStudioOriginalsDir, "第一卷")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "001.md")
	if err := os.WriteFile(path, []byte("小雨说：“停船。”"), 0644); err != nil {
		t.Fatal(err)
	}
	check(req, "silent", "spoken", "silent", "unknown")
	if err := os.WriteFile(path, []byte("小林：下雨了。"), 0644); err != nil {
		t.Fatal(err)
	}
	check(req, "spoken", "silent", "silent", "unknown")
}
