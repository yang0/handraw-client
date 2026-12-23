package server

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"

	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAssetKitUnifiedScanMigration(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	dir := t.TempDir()
	if err := saveNovelStudioManifest(dir, &NovelStudioManifest{Title: "山海"}); err != nil {
		t.Fatal(err)
	}
	old := &novelAssetScanReport{
		Characters: []scannedAssetCharacter{{Name: "林雪", Aliases: []string{"小雪"}, Appearance: "白裙", ChapterKeys: []string{"1", "8"}, Looks: []scannedAssetLook{{Label: "宴会", Identity: "王府嫡女", OutfitScene: "夜宴礼服", Appearance: "红裙", ChapterKeys: []string{"8"}}}}},
		Props:      []scannedAssetSimple{{Name: "剑", Description: "铁剑", ChapterKeys: []string{"8"}}},
		Scenes:     []scannedAssetSimple{{Name: "山谷", Description: "山谷", ChapterKeys: []string{"1"}}},
	}
	saveNovelLastScan(dir, old)
	for range 2 {
		if _, err := s.importScan(dir, scanImport{}, nil, true); err != nil {
			t.Fatal(err)
		}
	}
	backups, _ := filepath.Glob(filepath.Join(dir, novelStudioPlanningDir, novelStudioLastScanFile+".before-unification-*"))
	if len(backups) != 1 {
		t.Fatalf("backups %v", backups)
	}
	id := loadNovelLastScan(dir).ImportedKitID
	k, err := s.loadAssetKitDocUnlocked(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(k.Characters) != 1 || len(k.Props) != 1 || len(k.Scenes) != 1 || !k.Characters[0].Pending || len(k.Characters[0].Looks) != 3 || !k.Characters[0].Looks[0].IsBaseModel || len(k.Characters[0].Looks[2].ChapterKeys) != 1 || k.Characters[0].Looks[2].SourceLookID != k.Characters[0].Looks[0].ID {
		t.Fatalf("migration %+v", k)
	}
	ch := &k.Characters[0]
	ch.Looks[1].Appearance = "手改"
	ch.Looks[1].RefSpecs = []generateItemRef{{Path: "old.png"}}
	k, err = s.saveAssetKitDocUnlocked(k)
	if err != nil {
		t.Fatal(err)
	}
	report := &novelAssetScanReport{Characters: []scannedAssetCharacter{{Name: "小雪", Appearance: "更长的新描述", ChapterKeys: []string{"9", "10"}}}}
	if _, err = s.importScan(dir, scanImport{}, report, false); err != nil {
		t.Fatal(err)
	}
	k, err = s.loadAssetKitDocUnlocked(id)
	if err != nil {
		t.Fatal(err)
	}
	c := k.Characters[0]
	if len(k.Characters) != 1 || len(c.ChapterKeys) != 4 || c.ChapterKeys[3] != "10" || !c.Looks[0].IsBaseModel || c.Looks[1].Appearance != "手改" || c.Looks[1].Suggestions["appearance"] != "更长的新描述" || refSpecsFirstPath(c.Looks[1].RefSpecs) != "old.png" {
		t.Fatalf("lost edit %+v", c)
	}
}

func TestAssetKitLookDesignFieldsPersistOnMerge(t *testing.T) {
	k := &AssetKit{Name: "字段测试"}
	mergeScanAssets(k, scanImport{Characters: []scannedAssetCharacter{{Name: "林雪", Appearance: "白裙", Looks: []scannedAssetLook{{Label: "宴会", Identity: "王府嫡女", OutfitScene: "夜宴礼服", Appearance: "红裙"}}}}}, true)
	if len(k.Characters) != 1 || len(k.Characters[0].Looks) < 2 {
		t.Fatalf("expected character look, got %+v", k.Characters)
	}
	look := k.Characters[0].Looks[len(k.Characters[0].Looks)-1]
	if look.Identity != "王府嫡女" || look.OutfitScene != "夜宴礼服" {
		t.Fatalf("structured look fields were lost: %+v", look)
	}
}

func TestAssetKitSpecificLookVersion(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	k := &AssetKit{Name: "书"}
	mergeScanAssets(k, scanImport{Characters: []scannedAssetCharacter{{Name: "林雪", Appearance: "白裙", Looks: []scannedAssetLook{{Label: "宴会", Appearance: "红裙"}}}}}, true)
	c := &k.Characters[0]
	c.Looks[0].RefSpecs = []generateItemRef{{Path: "base.png"}}
	l := &c.Looks[2]
	l.RefSpecs = []generateItemRef{{Path: "old.png"}}
	req := assetKitBatchGenReq{Items: []assetKitBatchGenTarget{{Kind: "character", ItemID: c.ID, LookID: l.ID}}}
	if _, n, _ := planAssetKitBatchGen(k, req); n != 0 {
		t.Fatal("should skip existing")
	}
	l.NeedsUpdate = true
	units, n, _ := planAssetKitBatchGen(k, req)
	if n != 1 || units[0].steps[0].lookID != l.ID {
		t.Fatal("wrong look")
	}
	confirmBatchAssets(k, units)
	if !c.Looks[1].Pending || l.Pending {
		t.Fatal("confirmed wrong target")
	}
	l.Revision++
	l.Appearance = "新设定"
	saved, err := s.saveAssetKitDocUnlocked(k)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.persistBatchGenImageToKit(saved.ID, units[0].steps[0], "late.png"); err == nil {
		t.Fatal("accepted stale image")
	}
	after, err := s.loadAssetKitDocUnlocked(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	l = &after.Characters[0].Looks[2]
	if !l.NeedsUpdate || refSpecsFirstPath(l.RefSpecs) != "old.png" || len(l.PreviousImages) != 1 {
		t.Fatalf("stale result %+v", l)
	}
	units, _, _ = planAssetKitBatchGen(after, req)
	if _, err = s.persistBatchGenImageToKit(saved.ID, units[0].steps[0], "new.png"); err != nil {
		t.Fatal(err)
	}
	after, err = s.loadAssetKitDocUnlocked(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	l = &after.Characters[0].Looks[2]
	if l.NeedsUpdate || refSpecsFirstPath(l.RefSpecs) != "new.png" {
		t.Fatalf("new image %+v", l)
	}
}

func TestAssetKitAutoImportAdaptationScan(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	dir := t.TempDir()
	m := &NovelStudioManifest{Title: "试读", ActiveAdaptation: "改写"}
	if err := saveNovelStudioManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, novelStudioAdaptationsDir, m.ActiveAdaptation)
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	const text = "林雪穿着礼服。"
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	node := NovelStudioChapterNode{Key: "ch1", Title: "第一章", HasAdaptation: true, AdaptationPath: "a.md"}
	ck := buildScanWindowCacheKey("adaptation_first", "", []scanChapterInput{{Key: node.Key, Title: node.Title, Text: text}})
	saveNovelScanCache(dir, map[string]scanExtractWindowResult{ck: {Characters: []scanExtractEntity{{Name: "林雪", Scope: "ephemeral", Clues: "少女", LookClues: []scanExtractLookClue{{Label: "礼服", ChapterTitles: []string{node.Title}}}}}}})
	job := &novelAssetScanJob{Status: "running"}
	s.runTwoPhaseAssetScan(context.Background(), twoPhaseScanParams{projAbs: dir, manifest: m, adaptation: m.ActiveAdaptation, initEra: "现代", initWorld: "城市", textSource: "adaptation_first", job: job, windows: [][]NovelStudioChapterNode{{node}}, totalChs: 1})
	if job.Status != "done" || job.CacheHits != 1 || job.Report == nil || job.Report.ImportedKitID == "" {
		t.Fatalf("scan %+v", job)
	}
	k, err := s.loadAssetKitDocUnlocked(job.Report.ImportedKitID)
	if err != nil || len(k.Characters) != 1 || !k.Characters[0].Pending || len(k.Characters[0].Looks) != 3 || !k.Characters[0].Looks[0].IsBaseModel || len(k.Characters[0].Looks[2].ChapterKeys) != 1 {
		t.Fatalf("kit %+v %v", k, err)
	}
}

func TestAssetKitSharedEditsAndRescan(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	s.EnsureAssetKitsMigrated()
	k := &AssetKit{Name: "测试", Characters: []NovelCharacter{{Name: "林雪", ID: "a", ChapterKeys: []string{"a", "b"}, Looks: []NovelCharacterLook{
		{ID: "l1", Label: "白裙", Appearance: "白裙", RefSpecs: []generateItemRef{{Path: "a.png"}}},
		{ID: "l2", Label: "红裙", Appearance: "红裙", RefSpecs: []generateItemRef{{Path: "b.png"}}},
	}}}}
	k, err := s.saveAssetKitDocUnlocked(k)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	call := func(route string, body any) *AssetKit {
		t.Helper()
		r := doReq(t, h, s.Token, "POST", "/api/asset-kits/"+k.ID+route, body)
		if r.Code != 200 {
			t.Fatalf("%s %s", route, r.Body.String())
		}
		var out struct{ Kit *AssetKit }
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || out.Kit == nil {
			t.Fatal(r.Body.String())
		}
		return out.Kit
	}
	c := k.Characters[0]
	c.Looks[1].Appearance = "蓝裙"
	k = call("/items", map[string]any{"kind": "character", "character": c})
	c = k.Characters[0]
	if !c.Looks[0].IsBaseModel || c.Looks[1].NeedsUpdate || !c.Looks[2].NeedsUpdate || refSpecsFirstPath(c.Looks[2].RefSpecs) != "b.png" {
		t.Fatalf("look edit %+v", c)
	}
	c.BaseFeatures = "银发"
	k = call("/items", map[string]any{"kind": "character", "character": c})
	if !k.Characters[0].Looks[1].NeedsUpdate {
		t.Fatal("shared change missed base look")
	}
	k = call("/items/delete", map[string]any{"kind": "character", "itemId": "a"})
	mergeScanAssets(k, scanImport{Characters: []scannedAssetCharacter{{Name: "林雪"}}}, true)
	if len(k.Characters) != 1 || k.Characters[0].ID == "a" {
		t.Fatal("rescan did not create a fresh character")
	}
}

func TestAssetKitAmbiguityAndReattach(t *testing.T) {
	k := &AssetKit{Props: []NovelProp{{ID: "a", Name: "剑"}, {ID: "b", Name: "剑"}}}
	b := scanImport{Props: []scannedAssetSimple{{Name: "剑", ChapterKeys: []string{"1", "2"}}}}
	for range 2 {
		mergeScanAssets(k, b, true)
	}
	if len(k.Props) != 3 || k.Props[2].Suggestions["ambiguous"] == "" {
		t.Fatal("duplicate or overwritten ambiguous prop")
	}
	k.Props[2].ChapterKeys = nil
	mergeScanAssets(k, b, true)
	if len(k.Props[2].ChapterKeys) != 2 {
		t.Fatal("missing chapter associations")
	}
}

func TestAssetKitBatchLookRoundTrip(t *testing.T) {
	entered := make(chan struct{}, 3)
	release := make(chan struct{}, 2)
	png := base64.StdEncoding.EncodeToString(tinyPNG(t))
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/images/generations") && !strings.HasSuffix(r.URL.Path, "/images/edits") {
			http.NotFound(w, r)
			return
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		case <-time.After(12 * time.Second):
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"b64_json": png}}})
	}))
	defer mock.Close()
	defer close(release)
	s, cancel := setupTestServer(t, "")
	defer cancel()
	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{ID: "mockasset", Name: "Local test", Kind: "openai", Purpose: "image", BaseURL: mock.URL + "/v1", Enabled: true, Models: []settings.Model{{ID: "sheet", Label: "Sheet", Kind: "image"}}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.Set("provider:mockasset", "test-only"); err != nil {
		t.Fatal(err)
	}
	s.EnsureAssetKitsMigrated()
	k := &AssetKit{Name: "书"}
	mergeScanAssets(k, scanImport{Props: []scannedAssetSimple{{Name: "铜镜", Description: "铜镜"}}, Characters: []scannedAssetCharacter{{Name: "林雪", Appearance: "白裙", Looks: []scannedAssetLook{{Label: "宴会", Appearance: "红裙"}}}}}, true)
	k, err = s.saveAssetKitDocUnlocked(k)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	url := "/api/asset-kits/" + k.ID + "/batch-generate/"
	c := k.Characters[0]
	// Pre-populate the auto-created age base model with a real temp PNG so this test verifies queuing just [Looks[1], prop].
	baseImgPath := filepath.Join(t.TempDir(), "existing_base.png")
	if err := os.WriteFile(baseImgPath, tinyPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	c.Looks[0].RefSpecs = []generateItemRef{{Path: baseImgPath}}
	if _, err := s.saveAssetKitDocUnlocked(k); err != nil {
		t.Fatal(err)
	}
	req := assetKitBatchGenReq{Concurrency: 1, ModelRef: "mockasset:sheet", Items: []assetKitBatchGenTarget{{Kind: "character", ItemID: c.ID, LookID: c.Looks[1].ID}}}
	rr := doReq(t, h, s.Token, "POST", url+"start", req)
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var first, second struct{ Job assetKitBatchGenJob }
	if err := json.Unmarshal(rr.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(8 * time.Second):
		t.Fatal("first look never started")
	}
	// A duplicate should fail before it can confirm or dispatch anything.
	if dup := doReq(t, h, s.Token, "POST", url+"start", req); dup.Code == 200 {
		t.Fatal("duplicate look queued")
	}
	req.Items = []assetKitBatchGenTarget{{Kind: "prop", ItemID: k.Props[0].ID}}
	req.Concurrency = 4
	rr = doReq(t, h, s.Token, "POST", url+"start", req)
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &second) != nil {
		t.Fatal(rr.Body.String())
	}
	job := second.Job
	if first.Job.ID != job.ID || job.Concurrency != 1 || job.Total != 2 || job.Active != 1 ||
		!job.PendingKeys["prop:"+k.Props[0].ID] || !job.PendingKeys["character:"+c.ID+":"+c.Looks[1].ID] {
		t.Fatalf("incorrect shared queue %+v", job)
	}
	select {
	case <-entered:
		t.Fatal("append bypassed concurrency limit")
	case <-time.After(120 * time.Millisecond):
	}
	release <- struct{}{}
	select {
	case <-entered:
	case <-time.After(8 * time.Second):
		t.Fatal("queued prop never started")
	}
	release <- struct{}{}
	for deadline := time.Now().Add(12 * time.Second); ; {
		var status struct{ Job assetKitBatchGenJob }
		rr = doReq(t, h, s.Token, "GET", url+"status", nil)
		if err := json.Unmarshal(rr.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if status.Job.Status != "running" {
			if status.Job.Completed != 2 || status.Job.Failed != 0 || len(status.Job.PendingKeys) != 0 {
				t.Fatal(rr.Body.String())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("generation timed out")
		}
		time.Sleep(40 * time.Millisecond)
	}
	k, err = s.loadAssetKitDocUnlocked(k.ID)
	if err != nil {
		t.Fatal(err)
	}
	if k.Props[0].Pending || len(k.Props[0].RefSpecs) != 1 {
		t.Fatal("queued prop was not saved")
	}
	c = k.Characters[0]
	if !c.Looks[0].IsBaseModel || !c.Looks[2].Pending || len(c.Looks[2].RefSpecs) != 0 || c.Looks[1].Pending || len(c.Looks[1].RefSpecs) != 1 || c.Pending {
		t.Fatalf("incorrect look writeback: %+v", c)
	}
	if _, err := os.Stat(c.Looks[1].RefSpecs[0].Path); err != nil {
		t.Fatal(err)
	}
}

func TestAssetKitSeparateNamesWithSharedAliases(t *testing.T) {
	owners := scanAliasOwners{}
	owners.record([]scanExtractEntity{{Name: "林松", Aliases: []string{"大将军", "三郎", "王爷"}}})
	owners.record([]scanExtractEntity{{Name: "林青", Aliases: []string{"三郎", "我"}}, {Name: "柳安", Aliases: []string{"大将军"}}})
	if got := owners.unique("林松", []string{"王爷", "三郎", "大将军"}); len(got) != 1 || got[0] != "王爷" {
		t.Fatal(got)
	}
	k := &AssetKit{Characters: []NovelCharacter{{Name: "林松", ID: "a", Aliases: []string{"三郎", "大将军"}}}}
	mergeScanAssets(k, scanImport{Characters: []scannedAssetCharacter{{Name: "林青", Aliases: []string{"三郎"}}, {Name: "柳安", Aliases: []string{"大将军"}}}}, true)
	if len(k.Characters) != 3 || matchScanCharacter(k, "", "三郎", nil) != -2 || matchScanCharacter(k, "", "林青", []string{"三郎"}) != 1 {
		t.Fatalf("unexpected cast: %+v", k.Characters)
	}
}

func TestMergeScanAssetsDeduplicatesSynonymousSameAgeLooks(t *testing.T) {
	k := &AssetKit{
		Characters: []NovelCharacter{
			{
				ID:           "char_ren",
				Name:         "任雁行",
				ActiveLookID: "look_armor",
				Looks: []NovelCharacterLook{
					{ID: "look_armor", Label: "明光铠", Age: "15岁", PeriodTag: "血夜护宫", ChapterKeys: []string{"ch1"}},
				},
			},
		},
	}
	mergeScanAssets(k, scanImport{
		Characters: []scannedAssetCharacter{
			{
				Name: "任雁行",
				Looks: []scannedAssetLook{
					// Same age + synonymous label with age/gender suffix -> MUST merge into 明光铠
					{Label: "明光铠少年", Age: "15岁", PeriodTag: "出使前后", ChapterKeys: []string{"ch2"}},
					{Label: "15岁明光铠", Age: "15岁", ChapterKeys: []string{"ch3"}},
					// Distinct garment (adds outer robe) -> MUST stay separate
					{Label: "明光铠外罩素袍", Age: "15岁", PeriodTag: "垂帘初期", ChapterKeys: []string{"ch2"}},
					// Battle-damaged state variant -> MUST stay separate
					{Label: "明光铠战损", Age: "15岁", ChapterKeys: []string{"ch4"}},
					// Different age -> MUST stay separate
					{Label: "明光铠", Age: "25岁", ChapterKeys: []string{"ch10"}},
				},
			},
		},
	}, true)

	ch := k.Characters[0]
	var formal []NovelCharacterLook
	for _, lk := range ch.Looks {
		if !lk.IsBaseModel && !isBaseModelLabel(lk.Label) {
			formal = append(formal, lk)
		}
	}
	if len(formal) != 4 {
		t.Fatalf("expected 4 distinct formal looks (明光铠, 明光铠外罩素袍, 明光铠战损, 明光铠@25岁), got %d: %+v", len(formal), formal)
	}
	if formal[0].Label != "明光铠" || !slices.Contains(formal[0].ChapterKeys, "ch2") || !slices.Contains(formal[0].ChapterKeys, "ch3") {
		t.Fatalf("expected synonymous looks merged into 明光铠 with chapters ch1/ch2/ch3, got %+v", formal[0])
	}
}

func TestMergeScanSkipsAutoEphemeralProps(t *testing.T) {
	k := &AssetKit{
		Name:  "护国长公主",
		Props: []NovelProp{{ID: "prop_seal", Name: "玉玺", Scope: "core", ChapterKeys: []string{"ch1"}}},
	}
	// 1. Auto scan skips new ephemeral passing props, keeps core/arc, and still updates existing props.
	mergeScanAssets(k, scanImport{
		Props: []scannedAssetSimple{
			{Name: "写意小画", Scope: "ephemeral", Description: "两张薄纸", ChapterKeys: []string{"ch1"}},
			{Name: "素玉小冠", Scope: "ephemeral", Description: "光霁所戴发冠", ChapterKeys: []string{"ch2"}},
			{Name: "密信", Scope: "arc", Description: "火漆封口密函", ChapterKeys: []string{"ch1", "ch2"}},
			{Name: "玉玺", Scope: "ephemeral", Description: "传国玉玺", ChapterKeys: []string{"ch2"}},
		},
	}, true)
	if len(k.Props) != 2 {
		t.Fatalf("expected only existing 玉玺 + new arc 密信, got %d: %+v", len(k.Props), k.Props)
	}
	if k.Props[0].Name != "玉玺" || len(k.Props[0].ChapterKeys) != 2 {
		t.Fatalf("expected existing 玉玺 chapterKeys updated, got %+v", k.Props[0])
	}
	if k.Props[1].Name != "密信" || k.Props[1].Scope != "arc" {
		t.Fatalf("expected arc 密信 added, got %+v", k.Props[1])
	}

	// 2. Manual apply (auto=false) honors explicit user selection even if ephemeral.
	mergeScanAssets(k, scanImport{
		Props: []scannedAssetSimple{
			{Name: "临别酒盏", Scope: "ephemeral", Selected: true, Description: "青瓷小盏", ChapterKeys: []string{"ch3"}},
			{Name: "普通茶碗", Scope: "ephemeral", Selected: false, Description: "粗瓷茶碗", ChapterKeys: []string{"ch3"}},
		},
	}, false)
	if len(k.Props) != 3 || k.Props[2].Name != "临别酒盏" {
		t.Fatalf("expected explicitly selected prop imported, got %+v", k.Props)
	}
}
