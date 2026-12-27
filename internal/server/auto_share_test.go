package server

import (
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func TestAutoShareSettingsIndependentSwitchesAndValidation(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	// Default config: all 4 switches OFF, hardcoded 30s delay & skipWithRefs=true, 2/2/5/5.
	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/auto-share status=%d body=%s", rr.Code, rr.Body.String())
	}
	var snap AutoShareSnapshot
	if err := json.Unmarshal(rr.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Config.Enabled || snap.Config.Works.Enabled || snap.Config.Inspirations.Enabled ||
		snap.Config.Styles.Enabled || snap.Config.Layouts.Enabled {
		t.Fatalf("expected all switches off by default: %+v", snap.Config)
	}
	if snap.Config.DelaySeconds != 30 || !snap.Config.SkipWithRefs {
		t.Fatalf("expected hardcoded delaySeconds=30 & skipWithRefs=true, got %+v", snap.Config)
	}
	if snap.Config.Works.DefaultPrice != 2 || snap.Config.Inspirations.DefaultPrice != 2 ||
		snap.Config.Styles.DefaultPrice != 5 || snap.Config.Layouts.DefaultPrice != 5 {
		t.Fatalf("unexpected default prices: %+v", snap.Config)
	}

	// Invalid work tier (4) must be rejected with 400.
	rrBad := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"works": map[string]any{"defaultPrice": 4},
		},
	})
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid work price 4, got %d: %s", rrBad.Code, rrBad.Body.String())
	}

	// Turning ON ONLY styles MUST NOT turn on works/inspirations/layouts (#220).
	rrOne := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShareOnboarded": true,
		"autoShare": map[string]any{
			"styles": map[string]any{"enabled": true, "defaultPrice": 10},
		},
	})
	if rrOne.Code != http.StatusOK {
		t.Fatalf("enable styles failed: %d %s", rrOne.Code, rrOne.Body.String())
	}
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	var snap2 AutoShareSnapshot
	_ = json.Unmarshal(rr2.Body.Bytes(), &snap2)
	if !snap2.Config.Enabled || !snap2.Config.Styles.Enabled || snap2.Config.Styles.DefaultPrice != 10 {
		t.Fatalf("expected styles enabled at price 10, got %+v", snap2.Config)
	}
	if snap2.Config.Works.Enabled || snap2.Config.Inspirations.Enabled || snap2.Config.Layouts.Enabled {
		t.Fatalf("enabling styles MUST NOT enable other switches: %+v", snap2.Config)
	}

	// Turning OFF styles cleanly turns derived enabled back to false.
	_ = doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"styles": map[string]any{"enabled": false},
		},
	})
	rr3 := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	var snap3 AutoShareSnapshot
	_ = json.Unmarshal(rr3.Body.Bytes(), &snap3)
	if snap3.Config.Enabled || snap3.Config.Styles.Enabled {
		t.Fatalf("expected all switches off after disabling styles, got %+v", snap3.Config)
	}
}

func TestAutoShareQueueLifecycleHistoryScanAndGuardrails(t *testing.T) {
	var mu sync.Mutex
	var workPayloads []map[string]any
	var inspPayloads []map[string]any
	var minePublishPayloads []map[string]any

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/auth/me" || r.URL.Path == "/api/v1/me"):
			_ = json.NewEncoder(w).Encode(map[string]any{"username": "tester", "displayName": "Tester"})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "upload"):
			_ = json.NewEncoder(w).Encode(map[string]any{"url": "/uploads/test-cover.webp"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/me/generations":
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			workPayloads = append(workPayloads, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"workId": "W-AUTO-1",
				"url":    "/t/work-W-AUTO-1",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/inspirations":
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			inspPayloads = append(inspPayloads, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":  "INSP-AUTO-1",
				"url": "/inspirations/INSP-AUTO-1",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/me/resources/cover":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"uid":      "cov-auto-1",
				"imageUrl": "/api/library/assets/cov-auto-1/image",
			})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/me/resources/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/me/resources/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource": map[string]any{"id": id, "revision": 1},
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/me/resources"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "cursor": "1"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/publish") && strings.HasPrefix(r.URL.Path, "/api/v1/me/resources/"):
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			minePublishPayloads = append(minePublishPayloads, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"published": map[string]any{
					"code":   "CS-901",
					"status": "approved",
					"url":    "/styles/CS-901",
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found"})
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer func() {
		srv.StopAutoShare()
		cancel()
	}()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_autoshare_test_token")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "art.png")
	refPath := filepath.Join(tmp, "private_photo.png")
	writeTestPNGFile(t, imgPath, 256, 256, color.RGBA{200, 90, 60, 255})
	writeTestPNGFile(t, refPath, 128, 128, color.RGBA{40, 80, 140, 255})

	// Seed historical works BEFORE enabling auto-publish:
	// - 1 eligible historical work
	// - 1 historical work with ref image (MUST be excluded!)
	// - 1 already-published historical work (MUST be excluded!)
	histEligible := &store.Run{
		ID:              "run_hist_eligible",
		Mode:            "single",
		Title:           "历史未发布佳作",
		OriginalRequest: "暖纸咖啡屋",
		Recipe:          json.RawMessage(`{"styleIds":["FA-001"]}`),
		Status:          "done",
	}
	if err := srv.DB.InsertRun(histEligible, []store.Image{{ID: "img_h1", RunID: histEligible.ID, Idx: 0, Status: "done", Path: imgPath}}); err != nil {
		t.Fatal(err)
	}
	refMeta, _ := json.Marshal(map[string]any{
		"refs": []RunRefMeta{{Source: "upload", LocalPath: refPath}},
	})
	histRef := &store.Run{
		ID:              "run_hist_ref",
		Mode:            "single",
		Title:           "历史含参考图作品",
		OriginalRequest: "私密人像",
		Recipe:          json.RawMessage(`{"styleIds":["FA-001"]}`),
		Status:          "done",
		Meta:            refMeta,
	}
	if err := srv.DB.InsertRun(histRef, []store.Image{{ID: "img_h2", RunID: histRef.ID, Idx: 0, Status: "done", Path: imgPath}}); err != nil {
		t.Fatal(err)
	}
	histAlreadyPub := &store.Run{
		ID:              "run_hist_pub",
		Mode:            "single",
		Title:           "历史已发布作品",
		OriginalRequest: "旧作品",
		Recipe:          json.RawMessage(`{"styleIds":["FA-001"]}`),
		Status:          "done",
		PublishedWorkID: "W-OLD-1",
	}
	if err := srv.DB.InsertRun(histAlreadyPub, []store.Image{{ID: "img_h3", RunID: histAlreadyPub.ID, Idx: 0, Status: "done", Path: imgPath}}); err != nil {
		t.Fatal(err)
	}

	// Preview historical scan count before enabling: MUST report exactly 1 eligible work.
	rrPrev := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share/scan-preview?kind=work", nil)
	if rrPrev.Code != http.StatusOK {
		t.Fatalf("scan-preview failed: %d %s", rrPrev.Code, rrPrev.Body.String())
	}
	var prevRes struct {
		EligibleCount int `json:"eligibleCount"`
	}
	_ = json.Unmarshal(rrPrev.Body.Bytes(), &prevRes)
	if prevRes.EligibleCount != 1 {
		t.Fatalf("expected 1 eligible historical work, got %d", prevRes.EligibleCount)
	}

	// Enable ONLY works -> MUST auto-scan and enqueue ONLY histEligible (with historical=true).
	rrCfg := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"works": map[string]any{"enabled": true, "defaultPrice": 2},
		},
	})
	if rrCfg.Code != http.StatusOK {
		t.Fatalf("enable works failed: %d %s", rrCfg.Code, rrCfg.Body.String())
	}

	var snap AutoShareSnapshot
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	_ = json.Unmarshal(rrList.Body.Bytes(), &snap)
	if len(snap.Items) != 1 || snap.Items[0].TargetID != histEligible.ID || !snap.Items[0].Historical || snap.Items[0].Status != "pending" {
		t.Fatalf("expected exactly 1 pending historical work queued, got %+v", snap.Items)
	}

	// Publish that historical work immediately via /now -> publishes at default price 2.
	rrNow := doReq(t, h, srv.Token, http.MethodPost, "/api/auto-share/"+snap.Items[0].ID+"/now", map[string]any{})
	if rrNow.Code != http.StatusOK {
		t.Fatalf("POST now failed: %d %s", rrNow.Code, rrNow.Body.String())
	}
	mu.Lock()
	if len(workPayloads) != 1 || int(workPayloads[0]["price"].(float64)) != 2 {
		t.Fatalf("expected 1 work publish at price=2, got %+v", workPayloads)
	}
	mu.Unlock()

	// Privacy guardrails on new runs: ref-image run and autoShareSkip run are skipped transparently.
	srv.MaybeScheduleRunAutoShare(histRef.ID)
	privMeta, _ := json.Marshal(map[string]any{"autoShareSkip": true})
	privRun := &store.Run{
		ID:              "run_private_override",
		Mode:            "single",
		Title:           "仅本次私有作品",
		OriginalRequest: "内部草图",
		Recipe:          json.RawMessage(`{"styleIds":["FA-001"]}`),
		Status:          "done",
		Meta:            privMeta,
	}
	if err := srv.DB.InsertRun(privRun, []store.Image{{ID: "img_priv_1", RunID: privRun.ID, Idx: 0, Status: "done", Path: imgPath}}); err != nil {
		t.Fatal(err)
	}
	srv.MaybeScheduleRunAutoShare(privRun.ID)

	// Enqueue 2 normal runs -> test skip-all cancels all pending items cleanly.
	for _, rid := range []string{"run_batch_1", "run_batch_2"} {
		r := &store.Run{
			ID:              rid,
			Mode:            "single",
			Title:           "批量跳过测试 " + rid,
			OriginalRequest: "测试",
			Recipe:          json.RawMessage(`{"styleIds":["FA-001"]}`),
			Status:          "done",
		}
		_ = srv.DB.InsertRun(r, []store.Image{{ID: "img_" + rid, RunID: rid, Idx: 0, Status: "done", Path: imgPath}})
		srv.MaybeScheduleRunAutoShare(rid)
	}
	rrSkipAll := doReq(t, h, srv.Token, http.MethodPost, "/api/auto-share/skip-all", map[string]any{})
	if rrSkipAll.Code != http.StatusOK {
		t.Fatalf("skip-all failed: %d %s", rrSkipAll.Code, rrSkipAll.Body.String())
	}
	_ = json.Unmarshal(rrSkipAll.Body.Bytes(), &snap)
	if snap.PendingCount != 0 {
		t.Fatalf("expected 0 pending after skip-all, got %d", snap.PendingCount)
	}

	// Enable styles independently -> style without cover skipped, style with cover published at 5.
	_ = doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"styles": map[string]any{"enabled": true, "defaultPrice": 5},
		},
	})
	rrStyleCover := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"name":        "暖纸钢笔水彩",
		"description": "细腻针管笔轮廓叠加半透明暖橘水彩平涂",
		"image":       imgPath,
	})
	if rrStyleCover.Code != http.StatusOK {
		t.Fatalf("create style with cover failed: %d %s", rrStyleCover.Code, rrStyleCover.Body.String())
	}
	var coverResp struct {
		DocID string `json:"docId"`
	}
	_ = json.Unmarshal(rrStyleCover.Body.Bytes(), &coverResp)

	rrList = doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	_ = json.Unmarshal(rrList.Body.Bytes(), &snap)
	var styleQueueID string
	for _, it := range snap.Items {
		if it.Kind == "style" && it.TargetID == coverResp.DocID && it.Status == "pending" && it.Price == 5 {
			styleQueueID = it.ID
		}
	}
	if styleQueueID == "" {
		t.Fatalf("expected style with cover enqueued at price=5, items=%+v", snap.Items)
	}
	rrStyleNow := doReq(t, h, srv.Token, http.MethodPost, "/api/auto-share/"+styleQueueID+"/now", map[string]any{})
	if rrStyleNow.Code != http.StatusOK {
		t.Fatalf("publish style now failed: %d %s", rrStyleNow.Code, rrStyleNow.Body.String())
	}
	mu.Lock()
	if len(minePublishPayloads) != 1 || int(minePublishPayloads[0]["price"].(float64)) != 5 {
		t.Fatalf("expected 1 style publish at price=5, got %+v", minePublishPayloads)
	}
	mu.Unlock()

	// Enable inspirations + zero test delay -> direct-prompt run auto-publishes at default price 3.
	zero := time.Duration(0)
	srv.ensureAutoShare().testDelayOverride = &zero
	_ = doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"inspirations": map[string]any{"enabled": true, "defaultPrice": 3},
		},
	})
	directMeta, _ := json.Marshal(map[string]any{"directPrompt": true})
	directRun := &store.Run{
		ID:              "run_direct_auto",
		Mode:            "single",
		Title:           "直写灵感自动发布",
		OriginalRequest: "warm sunlit studio desk with botanical watercolor sketchbook",
		PromptZh:        "warm sunlit studio desk with botanical watercolor sketchbook",
		Recipe:          json.RawMessage(`{}`),
		Status:          "done",
		Meta:            directMeta,
	}
	if err := srv.DB.InsertRun(directRun, []store.Image{{ID: "img_dir_1", RunID: directRun.ID, Idx: 0, Status: "done", Path: imgPath, Prompt: directRun.PromptZh}}); err != nil {
		t.Fatal(err)
	}
	srv.MaybeScheduleRunAutoShare(directRun.ID)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(inspPayloads)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	mu.Lock()
	if len(inspPayloads) != 1 || int(inspPayloads[0]["price"].(float64)) != 3 {
		t.Fatalf("expected 1 direct-prompt inspiration auto-publish at price=3, got %+v", inspPayloads)
	}
	mu.Unlock()

	// Delete single queue entry via DELETE /api/auto-share/{id}.
	rrListBeforeDel := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	var snapBeforeDel AutoShareSnapshot
	_ = json.Unmarshal(rrListBeforeDel.Body.Bytes(), &snapBeforeDel)
	if len(snapBeforeDel.Items) == 0 {
		t.Fatalf("expected non-empty queue before single delete")
	}
	delTarget := snapBeforeDel.Items[0].ID
	rrDelOne := doReq(t, h, srv.Token, http.MethodDelete, "/api/auto-share/"+delTarget, nil)
	if rrDelOne.Code != http.StatusOK {
		t.Fatalf("DELETE single item failed: %d %s", rrDelOne.Code, rrDelOne.Body.String())
	}
	var snapAfterDel AutoShareSnapshot
	_ = json.Unmarshal(rrDelOne.Body.Bytes(), &snapAfterDel)
	if len(snapAfterDel.Items) != len(snapBeforeDel.Items)-1 {
		t.Fatalf("expected %d items after deleting one, got %d", len(snapBeforeDel.Items)-1, len(snapAfterDel.Items))
	}

	// Clear history removes completed/skipped items cleanly.
	rrClear := doReq(t, h, srv.Token, http.MethodDelete, "/api/auto-share/history", nil)
	if rrClear.Code != http.StatusOK {
		t.Fatalf("DELETE history failed: %d %s", rrClear.Code, rrClear.Body.String())
	}
	var snapCleared AutoShareSnapshot
	_ = json.Unmarshal(rrClear.Body.Bytes(), &snapCleared)
	if len(snapCleared.Items) != 0 {
		t.Fatalf("expected 0 items after clearing finished history, got %+v", snapCleared.Items)
	}

	// Historical inspiration scan via POST /api/auto-share/scan + UserSkipped vs restart-canceled (#220).
	longDelay := 30 * time.Second
	srv.ensureAutoShare().testDelayOverride = &longDelay
	_, err := srv.saveInspiration("insp_hist_x1", inspirationData{
		Title:     "历史 X 灵感",
		ImagePath: imgPath,
		Prompt:    "editorial hand-drawn poster of cozy teahouse",
		Source:    "x",
	})
	if err != nil {
		t.Fatal(err)
	}
	rrScan := doReq(t, h, srv.Token, http.MethodPost, "/api/auto-share/scan", map[string]any{})
	if rrScan.Code != http.StatusOK {
		t.Fatalf("POST /api/auto-share/scan failed: %d %s", rrScan.Code, rrScan.Body.String())
	}
	var scanRes struct {
		Queued   int               `json:"queued"`
		Snapshot AutoShareSnapshot `json:"snapshot"`
	}
	_ = json.Unmarshal(rrScan.Body.Bytes(), &scanRes)
	if scanRes.Queued < 1 {
		t.Fatalf("expected scan to queue historical inspiration, got queued=%d items=%+v", scanRes.Queued, scanRes.Snapshot.Items)
	}
	var histInspQueueID string
	for _, it := range scanRes.Snapshot.Items {
		if it.Kind == "inspiration" && it.TargetID == "insp_hist_x1" && it.Status == "pending" {
			histInspQueueID = it.ID
		}
	}
	if histInspQueueID == "" {
		t.Fatalf("expected insp_hist_x1 queued as pending, got %+v", scanRes.Snapshot.Items)
	}
	// User explicitly skips it -> subsequent scan MUST respect UserSkipped and not re-queue it.
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/auto-share/"+histInspQueueID+"/skip", map[string]any{})
	rrScan2 := doReq(t, h, srv.Token, http.MethodPost, "/api/auto-share/scan", map[string]any{})
	var scanRes2 struct {
		Queued int `json:"queued"`
	}
	_ = json.Unmarshal(rrScan2.Body.Bytes(), &scanRes2)
	for _, it := range srv.collectHistoricalEligible("inspiration") {
		if it.TargetID == "insp_hist_x1" {
			t.Fatalf("explicitly user-skipped inspiration must not be re-eligible")
		}
	}

	// Chrome Clipper POST /api/inspirations/clip must also schedule auto-publish (#220).
	clipDataURL := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="
	clipRec := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/clip", map[string]any{
		"title":        "Chrome 剪藏灵感",
		"imageDataUrl": clipDataURL,
		"prompt":       "watercolor sketch of autumn alley",
		"sourceUrl":    "https://x.com/example/status/123",
		"autoOrganize": false,
	})
	if clipRec.Code != http.StatusOK {
		t.Fatalf("POST /api/inspirations/clip failed: %d %s", clipRec.Code, clipRec.Body.String())
	}
	var clipOut struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	_ = json.Unmarshal(clipRec.Body.Bytes(), &clipOut)
	rrAfterClip := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	var snapAfterClip AutoShareSnapshot
	_ = json.Unmarshal(rrAfterClip.Body.Bytes(), &snapAfterClip)
	foundClipped := false
	for _, it := range snapAfterClip.Items {
		if it.Kind == "inspiration" && it.TargetID == clipOut.Item.ID && it.Status == "pending" {
			foundClipped = true
		}
	}
	if !foundClipped {
		t.Fatalf("expected Chrome-clipped inspiration %q to be scheduled for auto-publish, items=%+v", clipOut.Item.ID, snapAfterClip.Items)
	}
}

func TestAutoShareDuplicate409Skipped(t *testing.T) {
	cases := []struct {
		code       string
		status     int
		wantSkip   bool
		wantSubstr string
	}{
		{code: "duplicate_source_url", status: 409, wantSkip: true, wantSubstr: "相同出处"},
		{code: "duplicate_inspiration", status: 409, wantSkip: true, wantSubstr: "相同或高度相似"},
		{code: "similar_content_blocked", status: 409, wantSkip: true, wantSubstr: "相同或高度相似"},
		{code: "similar_content_warning", status: 409, wantSkip: true, wantSubstr: "手动确认仍要发布"},
		{code: "already_published_as_work", status: 409, wantSkip: true, wantSubstr: "发布过"},
		{code: "invalid_source_url", status: 400, wantSkip: false},
		{code: "price_above_level_cap", status: 403, wantSkip: false},
	}
	for _, tc := range cases {
		reason, ok := duplicateAutoShareSkipReason(&site.APIError{Status: tc.status, Code: tc.code, Message: "err"})
		if ok != tc.wantSkip {
			t.Errorf("code=%s status=%d: got skip=%v want %v", tc.code, tc.status, ok, tc.wantSkip)
		}
		if tc.wantSkip && tc.wantSubstr != "" && !strings.Contains(reason, tc.wantSubstr) {
			t.Errorf("code=%s: got reason %q, want substring %q", tc.code, reason, tc.wantSubstr)
		}
	}
}
