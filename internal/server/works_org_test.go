package server

import (
	"archive/zip"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func seedWorksOrgRun(t *testing.T, srv *Server, id, title, mode, style, model, modelLabel, outcome string, starred bool, createdAt time.Time, imgCount int) []string {
	t.Helper()
	worksDir := settings.Get().WorksDir
	runDir := filepath.Join(worksDir, "org_test", id)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	recipe := json.RawMessage(`{}`)
	if style != "" {
		b, _ := json.Marshal(map[string]any{"style1": style})
		recipe = b
	}
	meta := json.RawMessage(`{}`)
	if outcome != "" {
		b, _ := json.Marshal(map[string]any{"outcome": map[string]any{"rating": outcome}})
		meta = b
	}
	ts := createdAt.UTC().Format(time.RFC3339Nano)
	run := &store.Run{
		ID:              id,
		CreatedAt:       ts,
		UpdatedAt:       ts,
		Mode:            mode,
		Title:           title,
		OriginalRequest: title,
		Recipe:          recipe,
		Model:           model,
		ModelLabel:      modelLabel,
		Status:          "done",
		Dir:             runDir,
		Starred:         starred,
		Meta:            meta,
	}
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	var imgs []store.Image
	var paths []string
	for i := 0; i < imgCount; i++ {
		p := filepath.Join(runDir, filepath.Base(id)+"_"+string(rune('0'+i))+".png")
		if err := os.WriteFile(p, pngBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
		imgs = append(imgs, store.Image{
			ID:        id + "_img_" + string(rune('0'+i)),
			RunID:     id,
			Idx:       i,
			Status:    "done",
			Path:      p,
			Thumb:     p,
			CreatedAt: ts,
			UpdatedAt: ts,
		})
	}
	if err := srv.DB.InsertRun(run, imgs); err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestWorksOrgCollectionsTagsFiltersBatchAndDeleteSafety(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	now := time.Now().UTC()
	oldTime := now.AddDate(0, -2, 0)
	oldMonth := oldTime.Format("2006-01")

	p1 := seedWorksOrgRun(t, srv, "run_org_1", "咖啡手冲插画", "canvas", "FA-002", "site:gpt", "GPT Image", "hot", true, now, 3)
	seedWorksOrgRun(t, srv, "run_org_2", "英语词根pre图解", "single", "FA-002", "site:jimeng", "即梦", "", false, now.Add(-24*time.Hour), 1)
	seedWorksOrgRun(t, srv, "run_org_3", "角色定妆素模基准", "canvas", "FH-031", "site:gpt", "GPT Image", "", false, oldTime, 2)

	// 1. Create virtual collection
	rrCol := doReq(t, h, srv.Token, http.MethodPost, "/api/works/collections", map[string]any{
		"name":  "精选海报",
		"color": "#2E6F4E",
		"icon":  "🎨",
	})
	if rrCol.Code != http.StatusOK {
		t.Fatalf("create collection HTTP %d: %s", rrCol.Code, rrCol.Body.String())
	}
	var colResp struct {
		Collection store.WorkCollection `json:"collection"`
	}
	_ = json.Unmarshal(rrCol.Body.Bytes(), &colResp)
	colID := colResp.Collection.ID
	if colID == "" || colResp.Collection.Name != "精选海报" {
		t.Fatalf("unexpected collection: %+v", colResp.Collection)
	}

	// Update collection
	rrUpd := doReq(t, h, srv.Token, http.MethodPatch, "/api/works/collections/"+colID, map[string]any{
		"name": "商业海报",
	})
	if rrUpd.Code != http.StatusOK {
		t.Fatalf("update collection HTTP %d: %s", rrUpd.Code, rrUpd.Body.String())
	}

	// 2. Add run_org_1 to collection
	rrAdd := doReq(t, h, srv.Token, http.MethodPost, "/api/works/collections/"+colID+"/items", map[string]any{
		"runIds": []string{"run_org_1"},
		"action": "add",
	})
	if rrAdd.Code != http.StatusOK {
		t.Fatalf("add to collection HTTP %d: %s", rrAdd.Code, rrAdd.Body.String())
	}

	// 3. Batch tags
	rrTag := doReq(t, h, srv.Token, http.MethodPost, "/api/works/batch-tags", map[string]any{
		"runIds": []string{"run_org_1", "run_org_2"},
		"add":    []string{"#咖啡", "爆款"},
	})
	if rrTag.Code != http.StatusOK {
		t.Fatalf("batch tags HTTP %d: %s", rrTag.Code, rrTag.Body.String())
	}
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/works/batch-tags", map[string]any{
		"runIds": []string{"run_org_1"},
		"add":    []string{"小红书"},
	})

	// 4. Verify facets
	rrOrg := doReq(t, h, srv.Token, http.MethodGet, "/api/works/org", nil)
	if rrOrg.Code != http.StatusOK {
		t.Fatalf("GET /api/works/org HTTP %d: %s", rrOrg.Code, rrOrg.Body.String())
	}
	var orgResp struct {
		Facets store.WorksFacets `json:"facets"`
	}
	if err := json.Unmarshal(rrOrg.Body.Bytes(), &orgResp); err != nil {
		t.Fatal(err)
	}
	f := orgResp.Facets
	if f.Smart.All != 3 || f.Smart.Unorganized != 2 || f.Smart.Starred != 1 || f.Smart.Hot != 1 || f.Smart.Recent7d != 2 {
		t.Fatalf("unexpected smart counts: %+v", f.Smart)
	}
	if len(f.Collections) != 1 || f.Collections[0].Name != "商业海报" || f.Collections[0].RunCount != 1 {
		t.Fatalf("unexpected collections facet: %+v", f.Collections)
	}

	// 5. Filter queries
	checkCount := func(qs string, want int, firstID string) {
		t.Helper()
		rr := doReq(t, h, srv.Token, http.MethodGet, "/api/works?"+qs, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /api/works?%s HTTP %d: %s", qs, rr.Code, rr.Body.String())
		}
		var out struct {
			Items []store.Run `json:"items"`
			Total int         `json:"total"`
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		if out.Total != want {
			t.Fatalf("query %q: want total=%d, got %d (%+v)", qs, want, out.Total, out.Items)
		}
		if firstID != "" && (len(out.Items) == 0 || out.Items[0].ID != firstID) {
			t.Fatalf("query %q: want firstID=%s, got %+v", qs, firstID, out.Items)
		}
	}

	checkCount("hasImages=1&collectionId="+colID, 1, "run_org_1")
	checkCount("hasImages=1&collectionId=__unorganized__", 2, "")
	checkCount("hasImages=1&tag=咖啡,小红书", 1, "run_org_1")
	checkCount("hasImages=1&q=小红书", 1, "run_org_1")
	checkCount("hasImages=1&style=FA-002", 2, "")
	checkCount("hasImages=1&model=site:jimeng", 1, "run_org_2")
	checkCount("hasImages=1&outcome=hot", 1, "run_org_1")
	checkCount("hasImages=1&days=7", 2, "")
	checkCount("hasImages=1&month="+oldMonth, 1, "run_org_3")
	checkCount("hasImages=1&sort=most_images", 3, "run_org_1")
	checkCount("hasImages=1&sort=oldest", 3, "run_org_3")

	// 6. Batch star
	rrStar := doReq(t, h, srv.Token, http.MethodPost, "/api/works/batch-star", map[string]any{
		"runIds":  []string{"run_org_2", "run_org_3"},
		"starred": true,
	})
	if rrStar.Code != http.StatusOK {
		t.Fatalf("batch star HTTP %d: %s", rrStar.Code, rrStar.Body.String())
	}
	checkCount("hasImages=1&starred=1", 3, "")

	// 7. Batch ZIP export
	rrExp := doReq(t, h, srv.Token, http.MethodPost, "/api/works/batch-export", map[string]any{
		"runIds": []string{"run_org_1", "run_org_2"},
	})
	if rrExp.Code != http.StatusOK {
		t.Fatalf("batch export HTTP %d: %s", rrExp.Code, rrExp.Body.String())
	}
	var expResp struct {
		Path  string `json:"path"`
		Count int    `json:"count"`
	}
	_ = json.Unmarshal(rrExp.Body.Bytes(), &expResp)
	if expResp.Count != 4 {
		t.Fatalf("expected 4 exported images, got %d", expResp.Count)
	}
	zr, err := zip.OpenReader(expResp.Path)
	if err != nil {
		t.Fatalf("open exported zip: %v", err)
	}
	if len(zr.File) != 4 {
		t.Fatalf("expected 4 files inside zip, got %d", len(zr.File))
	}
	_ = zr.Close()

	// 8. Remove from collection & delete virtual collection must NEVER delete runs or disk files
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/works/collections/"+colID+"/items", map[string]any{
		"runIds": []string{"run_org_1"},
		"action": "remove",
	})
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/works/collections/"+colID, nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("delete collection HTTP %d: %s", rrDel.Code, rrDel.Body.String())
	}
	checkCount("hasImages=1", 3, "")
	if _, err := os.Stat(p1[0]); err != nil {
		t.Fatalf("expected disk image to stay intact after collection delete: %v", err)
	}
}

func TestWorksAIOrganizePlanFallbackAndApply(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	now := time.Now().UTC()

	seedWorksOrgRun(t, srv, "run_ai_1", "角色定妆 · 安妤 · 素模", "canvas", "FH-031", "site:gpt", "GPT", "", false, now, 1)
	seedWorksOrgRun(t, srv, "run_ai_2", "场景空镜 · 客厅沙发角", "canvas", "FH-031", "site:gpt", "GPT", "", false, now, 1)
	seedWorksOrgRun(t, srv, "run_ai_3", "单词 pre 词根图解", "single", "FA-002", "site:gpt", "GPT", "", false, now, 1)

	// 1. Heuristic fallback works cleanly when no LLM is reachable.
	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/works/ai-organize/plan", map[string]any{
		"scope": "unorganized",
	})
	if rrPlan.Code != http.StatusOK {
		t.Fatalf("ai-organize plan HTTP %d: %s", rrPlan.Code, rrPlan.Body.String())
	}
	var planResp struct {
		OK          bool                   `json:"ok"`
		TotalRuns   int                    `json:"totalRuns"`
		Degraded    bool                   `json:"degraded"`
		Collections []workOrganizeProposal `json:"collections"`
	}
	if err := json.Unmarshal(rrPlan.Body.Bytes(), &planResp); err != nil {
		t.Fatal(err)
	}
	if !planResp.OK || planResp.TotalRuns != 3 || len(planResp.Collections) < 2 {
		t.Fatalf("unexpected organize plan: %+v", planResp)
	}

	// 2. Apply proposed plan
	rrApply := doReq(t, h, srv.Token, http.MethodPost, "/api/works/ai-organize/apply", map[string]any{
		"collections": planResp.Collections,
	})
	if rrApply.Code != http.StatusOK {
		t.Fatalf("ai-organize apply HTTP %d: %s", rrApply.Code, rrApply.Body.String())
	}
	var applyResp struct {
		CollectionsCreated int `json:"collectionsCreated"`
		AssignedRuns       int `json:"assignedRuns"`
	}
	_ = json.Unmarshal(rrApply.Body.Bytes(), &applyResp)
	if applyResp.CollectionsCreated < 2 || applyResp.AssignedRuns != 3 {
		t.Fatalf("unexpected apply result: %+v", applyResp)
	}

	// 3. Unorganized should now be 0
	rrOrg := doReq(t, h, srv.Token, http.MethodGet, "/api/works/org", nil)
	var orgResp struct {
		Facets store.WorksFacets `json:"facets"`
	}
	_ = json.Unmarshal(rrOrg.Body.Bytes(), &orgResp)
	if orgResp.Facets.Smart.Unorganized != 0 {
		t.Fatalf("expected 0 unorganized runs after apply, got %d", orgResp.Facets.Smart.Unorganized)
	}

	// 4. Custom instruction heuristic routing: style and month
	rrStyle := doReq(t, h, srv.Token, http.MethodPost, "/api/works/ai-organize/plan", map[string]any{
		"scope":       "all",
		"instruction": "按画风分组",
	})
	if rrStyle.Code != http.StatusOK {
		t.Fatalf("ai-organize style plan HTTP %d: %s", rrStyle.Code, rrStyle.Body.String())
	}
	var styleResp struct {
		OK          bool                   `json:"ok"`
		Summary     string                 `json:"summary"`
		Collections []workOrganizeProposal `json:"collections"`
	}
	if err := json.Unmarshal(rrStyle.Body.Bytes(), &styleResp); err != nil {
		t.Fatal(err)
	}
	styleNames := map[string]bool{}
	for _, c := range styleResp.Collections {
		styleNames[c.Name] = true
	}
	if !styleResp.OK || !styleNames["FA-002"] || !styleNames["FH-031"] {
		t.Fatalf("expected FA-002 and FH-031 style groups, got %+v", styleResp)
	}

	wantMonth := now.Format("2006年01月")
	rrMonth := doReq(t, h, srv.Token, http.MethodPost, "/api/works/ai-organize/plan", map[string]any{
		"scope":       "all",
		"instruction": "按月份归档",
	})
	if rrMonth.Code != http.StatusOK {
		t.Fatalf("ai-organize month plan HTTP %d: %s", rrMonth.Code, rrMonth.Body.String())
	}
	var monthResp struct {
		OK          bool                   `json:"ok"`
		Collections []workOrganizeProposal `json:"collections"`
	}
	if err := json.Unmarshal(rrMonth.Body.Bytes(), &monthResp); err != nil {
		t.Fatal(err)
	}
	if !monthResp.OK || len(monthResp.Collections) != 1 || monthResp.Collections[0].Name != wantMonth {
		t.Fatalf("expected single month group %q, got %+v", wantMonth, monthResp)
	}

	// 5. Test strict JSON parser helper
	sum, cols, err := parseWorkOrganizePlanJSON(
		`{"summary":"完成","collections":[{"name":"测试组","color":"#2E6F4E","icon":"🎨","tags":["#标签A"],"runIds":["run_ai_1","invalid_id"]}]}`,
		map[string]bool{"run_ai_1": true},
	)
	if err != nil || sum != "完成" || len(cols) != 1 || len(cols[0].RunIDs) != 1 || cols[0].Tags[0] != "标签A" {
		t.Fatalf("unexpected parseWorkOrganizePlanJSON result: sum=%q cols=%+v err=%v", sum, cols, err)
	}
}

func TestWorksSearchMultiKeywordAndSelectAllIDs(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	now := time.Now().UTC()

	// Seed run_s_1 with a per-image theme so image-level search recall is tested.
	runS1Dir := filepath.Join(settings.Get().WorksDir, "org_test", "run_s_1")
	_ = os.MkdirAll(runS1Dir, 0o755)
	runS1Img := filepath.Join(runS1Dir, "run_s_1_0.png")
	_ = os.WriteFile(runS1Img, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}, 0o644)
	tsS1 := now.Format(time.RFC3339Nano)
	if err := srv.DB.InsertRun(&store.Run{
		ID:              "run_s_1",
		CreatedAt:       tsS1,
		UpdatedAt:       tsS1,
		Mode:            "canvas",
		Title:           "安妤宫廷立绘",
		OriginalRequest: "安妤宫廷立绘",
		Recipe:          json.RawMessage(`{"style1":"FH-031"}`),
		Model:           "site:gpt",
		ModelLabel:      "GPT",
		Status:          "done",
		Dir:             runS1Dir,
	}, []store.Image{{
		ID:        "run_s_1_img_0",
		RunID:     "run_s_1",
		Idx:       0,
		Theme:     "战甲雪夜守门",
		Status:    "done",
		Path:      runS1Img,
		Thumb:     runS1Img,
		CreatedAt: tsS1,
		UpdatedAt: tsS1,
	}}); err != nil {
		t.Fatal(err)
	}
	seedWorksOrgRun(t, srv, "run_s_2", "咖啡手冲插画", "single", "FA-002", "site:gpt", "GPT", "", false, now.Add(-time.Minute), 1)
	seedWorksOrgRun(t, srv, "run_s_3", "咖啡豆包装海报", "canvas", "FA-002", "site:gpt", "GPT", "", false, now.Add(-2*time.Minute), 1)

	// 0. Per-image theme search recall
	rrTheme := doReq(t, h, srv.Token, http.MethodGet, "/api/works/ids?hasImages=1&q=%E6%88%98%E7%94%B2%20%E9%9B%AA%E5%A4%9C", nil)
	if rrTheme.Code != http.StatusOK {
		t.Fatalf("GET /api/works/ids theme HTTP %d: %s", rrTheme.Code, rrTheme.Body.String())
	}
	var themeResp struct {
		IDs   []string `json:"ids"`
		Total int      `json:"total"`
	}
	if err := json.Unmarshal(rrTheme.Body.Bytes(), &themeResp); err != nil {
		t.Fatal(err)
	}
	if themeResp.Total != 1 || len(themeResp.IDs) != 1 || themeResp.IDs[0] != "run_s_1" {
		t.Fatalf("expected only run_s_1 for '战甲 雪夜', got %+v", themeResp)
	}

	// 1. Multi-keyword AND search across title + fields
	rrMulti := doReq(t, h, srv.Token, http.MethodGet, "/api/works/ids?hasImages=1&q=%E5%92%96%E5%95%A1%20%E6%89%8B%E5%86%B2", nil)
	if rrMulti.Code != http.StatusOK {
		t.Fatalf("GET /api/works/ids multi HTTP %d: %s", rrMulti.Code, rrMulti.Body.String())
	}
	var multiResp struct {
		IDs   []string `json:"ids"`
		Total int      `json:"total"`
	}
	if err := json.Unmarshal(rrMulti.Body.Bytes(), &multiResp); err != nil {
		t.Fatal(err)
	}
	if multiResp.Total != 1 || len(multiResp.IDs) != 1 || multiResp.IDs[0] != "run_s_2" {
		t.Fatalf("expected only run_s_2 for '咖啡 手冲', got %+v", multiResp)
	}

	// 2. Broad search -> select all IDs -> create collection -> assign -> batch tag
	rrAll := doReq(t, h, srv.Token, http.MethodGet, "/api/works/ids?hasImages=1&q=%E5%92%96%E5%95%A1", nil)
	var allResp struct {
		IDs   []string `json:"ids"`
		Total int      `json:"total"`
	}
	_ = json.Unmarshal(rrAll.Body.Bytes(), &allResp)
	if allResp.Total != 2 || len(allResp.IDs) != 2 {
		t.Fatalf("expected 2 ids for '咖啡', got %+v", allResp)
	}

	rrCol := doReq(t, h, srv.Token, http.MethodPost, "/api/works/collections", map[string]any{
		"name":  "咖啡专题",
		"color": "#B07D2B",
		"icon":  "☕",
	})
	var colResp struct {
		Collection store.WorkCollection `json:"collection"`
	}
	_ = json.Unmarshal(rrCol.Body.Bytes(), &colResp)

	rrAssign := doReq(t, h, srv.Token, http.MethodPost, "/api/works/collections/"+colResp.Collection.ID+"/items", map[string]any{
		"runIds": allResp.IDs,
		"action": "add",
	})
	if rrAssign.Code != http.StatusOK {
		t.Fatalf("assign searched ids HTTP %d: %s", rrAssign.Code, rrAssign.Body.String())
	}

	rrTag := doReq(t, h, srv.Token, http.MethodPost, "/api/works/batch-tags", map[string]any{
		"runIds": allResp.IDs,
		"add":    []string{"咖啡"},
	})
	if rrTag.Code != http.StatusOK {
		t.Fatalf("batch tag searched ids HTTP %d: %s", rrTag.Code, rrTag.Body.String())
	}

	// Verify collection now holds exactly those 2 runs
	rrCheck := doReq(t, h, srv.Token, http.MethodGet, "/api/works/ids?hasImages=1&collectionId="+colResp.Collection.ID+"&tag=%E5%92%96%E5%95%A1", nil)
	var checkResp struct {
		IDs   []string `json:"ids"`
		Total int      `json:"total"`
	}
	_ = json.Unmarshal(rrCheck.Body.Bytes(), &checkResp)
	if checkResp.Total != 2 || len(checkResp.IDs) != 2 {
		t.Fatalf("expected 2 tagged runs in collection, got %+v", checkResp)
	}
}
