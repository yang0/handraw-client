package server

import "testing"

func TestNovelStudioDefaultStyleInheritance(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	dir := t.TempDir()
	kit, err := s.saveAssetKitDocUnlocked(&AssetKit{Name: "画风", DefaultStyleID: "FA-001", Characters: []NovelCharacter{
		{ID: "c", Name: "小白", ActiveLookID: "day", Looks: []NovelCharacterLook{
			{ID: "day", Label: "常服", Appearance: "白衣", StyleID: "FA-001", RefSpecs: []generateItemRef{{Path: "day.png"}}},
			{ID: "night", Label: "夜行", Appearance: "夜行服", StyleID: "FA-002"},
			{ID: "pinned", Label: "盛装", Appearance: "礼服", StyleID: "FA-001", StylePinned: true},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err = saveNovelStudioManifest(dir, &NovelStudioManifest{Title: "测试", AssetKitID: kit.ID, DefaultStyleID: "FA-001"}); err != nil {
		t.Fatal(err)
	}
	update := func(id string) {
		t.Helper()
		rr := doReq(t, s.Handler(), s.Token, "POST", "/api/novel-studio/projects/meta", map[string]any{"dir": dir, "defaultStyleId": id})
		if rr.Code != 200 {
			t.Fatalf("%d: %s", rr.Code, rr.Body.String())
		}
		if err := s.saveScanWorld(dir, "古风", "古代", "京城"); err != nil {
			t.Fatal(err)
		}
		m, err := loadNovelStudioManifest(dir)
		if err != nil || m.DefaultStyleID != id || m.AssetKitID != kit.ID {
			t.Fatalf("manifest %+v: %v", m, err)
		}
		kit, err = s.loadAssetKitDocUnlocked(kit.ID)
		if err != nil || kit.DefaultStyleID != id {
			t.Fatalf("kit %+v: %v", kit, err)
		}
		looks := kit.Characters[0].Looks
		if len(looks) != 3 || looks[0].StyleID != "" || looks[0].StylePinned || looks[1].StyleID != "FA-002" || !looks[1].StylePinned || looks[2].StyleID != "FA-001" || !looks[2].StylePinned || refSpecsFirstPath(looks[0].RefSpecs) != "day.png" {
			t.Fatalf("lost look styles or image: %+v", looks)
		}
	}
	update("FA-002")
	update("FA-003")
	skip := false
	for _, tc := range []struct{ override, project, day, night, pinned string }{
		{"", "", "FA-003", "FA-002", "FA-001"},
		{"", "FA-004", "FA-004", "FA-002", "FA-001"},
		{"FA-005", "FA-004", "FA-005", "FA-005", "FA-005"},
	} {
		units, _, _ := planAssetKitBatchGen(kit, assetKitBatchGenReq{StyleID: tc.override, ProjectStyleID: tc.project, IncludeExtraLooks: true, SkipExisting: &skip})
		got := map[string]string{}
		for _, u := range units {
			for _, step := range u.steps {
				got[step.lookID] = step.styleID
			}
		}
		if got["day"] != tc.day || got["night"] != tc.night || got["pinned"] != tc.pinned {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
	update("")
}

func TestNovelStudioDefaultStyleBeforeInventory(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	dir := t.TempDir()
	for _, kid := range []string{"", "missing"} {
		if err := saveNovelStudioManifest(dir, &NovelStudioManifest{Title: "测试", AssetKitID: kid, DefaultStyleID: "old"}); err != nil {
			t.Fatal(err)
		}
		rr := doReq(t, s.Handler(), s.Token, "POST", "/api/novel-studio/projects/meta", map[string]any{"dir": dir, "defaultStyleId": "new"})
		m, err := loadNovelStudioManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		if kid == "" {
			if rr.Code != 200 || m.DefaultStyleID != "new" {
				t.Fatal(rr.Body.String(), m)
			}
		} else if rr.Code == 200 || m.DefaultStyleID != "old" {
			t.Fatal("failed kit update changed project", m)
		}
	}
}
