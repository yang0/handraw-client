package server

import "testing"

func TestNovelStudioVisualReuse(t *testing.T) {
	a := scanChapterInput{Key: "a", Title: "甲", Text: "林雪和守门弟子进城。"}
	b := scanChapterInput{Key: "b", Title: "乙", Text: "阿雪和守门弟子离城。"}
	pair := []scanChapterInput{a, b}
	for _, tc := range []struct {
		name, who, mode string
		inputs          []scanChapterInput
		prior           NovelCharacter
		want            string
	}{
		{"同批跨章别名", "林雪", "individual", pair, NovelCharacter{}, "arc"},
		{"同章重复提取", "林雪", "individual", []scanChapterInput{a, a, a}, NovelCharacter{}, "ephemeral"},
		{"群演", "守门弟子", "generic", pair, NovelCharacter{}, "ephemeral"},
		{"旧格式群演", "守门弟子", "", pair, NovelCharacter{}, "ephemeral"},
		{"单章连续镜头", "守门弟子", "required", pair[:1], NovelCharacter{}, "arc"},
		{"只提及", "林雪", "mention", pair, NovelCharacter{}, "ephemeral"},
		{"分批追加", "林雪", "individual", pair[1:], NovelCharacter{ChapterKeys: []string{"a"}}, "arc"},
		{"屏蔽", "林雪", "individual", pair, NovelCharacter{AssetReview: AssetReview{BlockedChapters: []string{"a"}}}, "ephemeral"},
		{"已有核心", "林雪", "individual", pair, NovelCharacter{Scope: "core"}, "core"},
		{"未命中不按批次推断", "陆离", "individual", pair, NovelCharacter{}, "ephemeral"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rc := scanExtractEntity{Name: tc.who, Continuity: tc.mode}
			if tc.who == "林雪" {
				rc.Aliases = []string{"阿雪"}
			}
			var e scanReuseEvidence
			c := scannedAssetCharacter{Name: tc.who, Scope: "ephemeral"}
			c.ChapterKeys = e.observe(rc, tc.inputs, nil)
			e.classify(&c, tc.prior)
			if c.Scope != tc.want || c.Selected != (tc.want != "ephemeral") {
				t.Fatalf("%+v", c)
			}
		})
	}
	var e scanReuseEvidence
	keys := e.observe(scanExtractEntity{Name: "林雪"}, pair, []scanExtractChapter{{Title: "乙", Characters: []string{"林雪"}}})
	if len(keys) != 1 || keys[0] != "b" {
		t.Fatalf("cast should override text mentions: %v", keys)
	}
}

func TestAssetKitScanPromotesExistingExtra(t *testing.T) {
	k := &AssetKit{Characters: []NovelCharacter{{Name: "林雪", ID: "x", Scope: "ephemeral", ChapterKeys: []string{"a"}}}}
	mergeScanAssets(k, scanImport{Characters: []scannedAssetCharacter{{Name: "林雪", Scope: "arc", ChapterKeys: []string{"b"}}}}, true)
	if len(k.Characters) != 1 || k.Characters[0].Scope != "arc" || len(k.Characters[0].ChapterKeys) != 2 {
		t.Fatalf("%+v", k.Characters)
	}
}
