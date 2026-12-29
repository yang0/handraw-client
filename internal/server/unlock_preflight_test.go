package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
)

func TestUnlockPreflightDeterministicRejectionClassification(t *testing.T) {
	for _, code := range []string{"asset_locked", "resource_locked", "insufficient_credits"} {
		err := &site.APIError{Status: http.StatusBadGateway, Code: code, Message: "blocked"}
		if !site.IsDeterministicAPIError(err) {
			t.Fatalf("expected IsDeterministicAPIError(%q) to be true", code)
		}
		if site.IsTransientGatewayError(err) {
			t.Fatalf("expected IsTransientGatewayError(%q) to be false", code)
		}
	}
}

func TestUnlockPreflightSiteAPIErrorPassthroughAndAllowCashCover(t *testing.T) {
	var (
		lastUnlockPath string
		lastUnlockBody map[string]any
		workBody       map[string]any
		inspBody       map[string]any
	)
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/community/resources/CS-001/unlock" && r.Method == http.MethodPost:
			lastUnlockPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&lastUnlockBody)
			w.WriteHeader(http.StatusPaymentRequired)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":              "积分不足",
				"code":               "insufficient_credits",
				"lockedAssets":       []map[string]any{{"code": "CS-001", "name": "星河水彩", "unlockCost": 12}},
				"totalUnlockCost":    12,
				"cost":               12,
				"credits":            4,
				"balanceCredits":     4,
				"shortfallPoints":    8,
				"shortfallCents":     80,
				"cashBalanceCents":   500,
				"canCashCover":       true,
				"rechargeUrl":        "/wallet?tab=points",
				"needCents":          80,
				"availableCents":     500,
				"freeQuotaRemaining": 3,
				"conflictTarget":     map[string]any{"url": "/styles/CS-001", "title": "星河水彩"},
			})
		case r.URL.Path == "/api/unlocks" && r.Method == http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["targetType"] == "work" {
				workBody = body
			} else {
				lastUnlockPath = r.URL.Path
				lastUnlockBody = body
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "credits": 0, "cashDeductedCents": 80})
		case r.URL.Path == "/api/inspirations/insp_1/unlock" && r.Method == http.MethodPost:
			_ = json.NewDecoder(r.Body).Decode(&inspBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_test_unlock_passthrough")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// 1. Default community unlock (allowCashCover=false) keeps /api/v1/community/resources/{code}/unlock
	// and preserves ALL structured economy/unlock fields from *site.APIError.Raw.
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/resources/community/CS-001/unlock", nil)
	if rr.Code != http.StatusPaymentRequired {
		t.Fatalf("expected 402, got %d %s", rr.Code, rr.Body.String())
	}
	if lastUnlockPath != "/api/v1/community/resources/CS-001/unlock" {
		t.Fatalf("expected community unlock endpoint, got %q", lastUnlockPath)
	}
	var payload map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["code"] != "insufficient_credits" {
		t.Fatalf("expected code=insufficient_credits, got %v", payload["code"])
	}
	expectedNums := map[string]float64{
		"totalUnlockCost":    12,
		"cost":               12,
		"credits":            4,
		"balanceCredits":     4,
		"shortfallPoints":    8,
		"shortfallCents":     80,
		"cashBalanceCents":   500,
		"needCents":          80,
		"availableCents":     500,
		"freeQuotaRemaining": 3,
	}
	for k, want := range expectedNums {
		got, ok := payload[k].(float64)
		if !ok || got != want {
			t.Fatalf("expected %s=%v, got %v (payload=%s)", k, want, payload[k], rr.Body.String())
		}
	}
	if payload["canCashCover"] != true {
		t.Fatalf("expected canCashCover=true, got %v", payload["canCashCover"])
	}
	if payload["rechargeUrl"] != "/wallet?tab=points" {
		t.Fatalf("expected rechargeUrl preserved, got %v", payload["rechargeUrl"])
	}
	if payload["siteBase"] != mockSite.URL {
		t.Fatalf("expected siteBase=%q, got %v", mockSite.URL, payload["siteBase"])
	}
	if la, ok := payload["lockedAssets"].([]any); !ok || len(la) != 1 {
		t.Fatalf("expected lockedAssets preserved, got %v", payload["lockedAssets"])
	}
	if ct, ok := payload["conflictTarget"].(map[string]any); !ok || ct["fullUrl"] != mockSite.URL+"/styles/CS-001" {
		t.Fatalf("expected conflictTarget with resolved fullUrl, got %v", payload["conflictTarget"])
	}

	// 2. allowCashCover=true routes resCommunityUnlock directly to POST /api/unlocks.
	rrCash := doReq(t, h, srv.Token, http.MethodPost, "/api/resources/community/CS-001/unlock", map[string]any{
		"allowCashCover": true,
	})
	if rrCash.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowCashCover unlock, got %d %s", rrCash.Code, rrCash.Body.String())
	}
	if lastUnlockPath != "/api/unlocks" {
		t.Fatalf("expected direct /api/unlocks when allowCashCover=true, got %q", lastUnlockPath)
	}
	if lastUnlockBody["targetType"] != "asset" || lastUnlockBody["targetId"] != "CS-001" || lastUnlockBody["allowCashCover"] != true {
		t.Fatalf("unexpected /api/unlocks body: %+v", lastUnlockBody)
	}

	// 3. siteWorkUnlock forwards allowCashCover=true to POST /api/unlocks.
	rrWork := doReq(t, h, srv.Token, http.MethodPost, "/api/site/works/work_42/unlock", map[string]any{
		"allowCashCover": true,
	})
	if rrWork.Code != http.StatusOK {
		t.Fatalf("siteWorkUnlock failed: %d %s", rrWork.Code, rrWork.Body.String())
	}
	if workBody["targetType"] != "work" || workBody["targetId"] != "work_42" || workBody["allowCashCover"] != true {
		t.Fatalf("unexpected siteWorkUnlock body: %+v", workBody)
	}

	// 4. siteInspirationUnlock forwards allowCashCover=true to POST /api/inspirations/{id}/unlock.
	rrInsp := doReq(t, h, srv.Token, http.MethodPost, "/api/site/inspirations/insp_1/unlock", map[string]any{
		"allowCashCover": true,
	})
	if rrInsp.Code != http.StatusOK {
		t.Fatalf("siteInspirationUnlock failed: %d %s", rrInsp.Code, rrInsp.Body.String())
	}
	if inspBody["allowCashCover"] != true {
		t.Fatalf("expected allowCashCover=true forwarded to inspiration unlock, got %+v", inspBody)
	}
}

func TestUnlockPreflightExecuteGenerateBalanceSnapshot(t *testing.T) {
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/community/resources":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"id":            "CS-001",
						"code":          "CS-001",
						"kind":          "style",
						"sourceType":    "community",
						"name":          "星河水彩",
						"unlockCost":    12,
						"unlocked":      false,
						"isMine":        false,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
		case "/api/economy":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"points": 5,
				"cash": map[string]any{
					"balanceCents": 100,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_test_balance_snap")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"modelRef": "site:seedream-4.5",
		"input":    map[string]any{"theme": "喝茶小猫", "style": "CS-001", "ratio": "3:4"},
	})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 asset_locked, got %d %s", rr.Code, rr.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["code"] != "asset_locked" {
		t.Fatalf("expected asset_locked, got %v", payload["code"])
	}
	if payload["totalUnlockCost"] != float64(12) ||
		payload["balanceCredits"] != float64(5) ||
		payload["cashBalanceCents"] != float64(100) ||
		payload["shortfallPoints"] != float64(7) ||
		payload["canCashCover"] != true {
		t.Fatalf("expected enriched balance snapshot (cost=12, pts=5, cash=100, shortfall=7, canCashCover=true), got %s", rr.Body.String())
	}
}

func TestUnlockPreflightAssetKitBatchGenAndFatalStructuredErrors(t *testing.T) {
	var genCalls atomic.Int32
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/community/resources":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"id":            "CS-777",
						"code":          "CS-777",
						"kind":          "style",
						"sourceType":    "community",
						"name":          "国风重彩",
						"unlockCost":    15,
						"unlocked":      false,
						"isMine":        false,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
		case "/api/economy":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"points": 2,
				"cash":   map[string]any{"balanceCents": 50},
			})
		case "/api/studio/generate":
			genCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_test_kit_preflight")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// Create an asset kit with a character whose look uses locked style CS-777.
	kit := &AssetKit{
		ID:             "kit_preflight_1",
		Name:           "测试资产库",
		DefaultStyleID: "001",
		Characters: []NovelCharacter{
			{
				ID:         "ch_1",
				Name:       "林小雨",
				Appearance: "黑发马尾，白色风衣",
				Looks: []NovelCharacterLook{
					{
						ID:         "look_1",
						Label:      "默认常态",
						Appearance: "黑发马尾，白色风衣",
						StyleID:    "CS-777",
					},
				},
				ActiveLookID: "look_1",
			},
		},
	}
	srv.assetKitMu.Lock()
	if _, err := srv.saveAssetKitDocUnlocked(kit); err != nil {
		srv.assetKitMu.Unlock()
		t.Fatalf("save kit: %v", err)
	}
	srv.assetKitMu.Unlock()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/asset-kits/kit_preflight_1/batch-generate/start", map[string]any{
		"modelRef": "site:seedream-4.5",
	})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected immediate 403 asset_locked before spawning workers, got %d %s", rr.Code, rr.Body.String())
	}
	var payload map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &payload)
	if payload["code"] != "asset_locked" || payload["totalUnlockCost"] != float64(15) || payload["shortfallPoints"] != float64(13) || payload["canCashCover"] != false {
		t.Fatalf("unexpected preflight 403 payload: %s", rr.Body.String())
	}
	if genCalls.Load() != 0 {
		t.Fatalf("expected 0 generate calls when preflight fails, got %d", genCalls.Load())
	}

	// Verify isAssetBatchGenFatalErr catches asset_locked / resource_locked / insufficient_credits.
	for _, errCase := range []error{
		&apiError{Status: http.StatusForbidden, Code: "asset_locked", Msg: "locked"},
		&apiError{Status: http.StatusForbidden, Code: "resource_locked", Msg: "locked"},
		&apiError{Status: http.StatusPaymentRequired, Code: "insufficient_credits", Msg: "no credits"},
		&site.APIError{Status: http.StatusForbidden, Code: "asset_locked", Message: "locked"},
		&site.APIError{Status: http.StatusPaymentRequired, Code: "insufficient_credits", Message: "no credits"},
	} {
		if !isAssetBatchGenFatalErr(errCase) {
			t.Fatalf("expected isAssetBatchGenFatalErr=true for %v", errCase)
		}
	}

	// Verify job cloning & JSON serialization preserve lastErrorCode and lastErrorExtra.
	job := &assetKitBatchGenJob{
		ID:             "akg_err_test",
		KitID:          "kit_preflight_1",
		Status:         "error",
		LastError:      "尚未解锁社区画风 CS-777",
		LastErrorCode:  "asset_locked",
		LastErrorExtra: map[string]any{"totalUnlockCost": 15, "shortfallPoints": 13},
	}
	cloned := cloneAssetKitBatchGenJob(job)
	raw, err := json.Marshal(cloned)
	if err != nil {
		t.Fatalf("marshal job: %v", err)
	}
	if !strings.Contains(string(raw), `"lastErrorCode":"asset_locked"`) || !strings.Contains(string(raw), `"totalUnlockCost":15`) {
		t.Fatalf("expected structured lastErrorCode/lastErrorExtra in job JSON, got %s", string(raw))
	}
}

func TestUnlockPreflightCanvasSheetXHSBatchAndNovelAutopilot(t *testing.T) {
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/community/resources":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"id":            "CS-888",
						"code":          "CS-888",
						"kind":          "style",
						"sourceType":    "community",
						"name":          "赛博水墨",
						"unlockCost":    10,
						"unlocked":      false,
						"isMine":        false,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
					{
						"id":            "CL-888",
						"code":          "CL-888",
						"kind":          "layout",
						"sourceType":    "community",
						"name":          "悬疑九宫格",
						"unlockCost":    8,
						"unlocked":      false,
						"isMine":        false,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
		case "/api/economy":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"points": 3,
				"cash":   map[string]any{"balanceCents": 200},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_test_canvas_preflight")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// 1. Canvas sheet-jobs/start preflight blocks locked style + layout before creating job.
	rrSheet := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/sheet-jobs/start", map[string]any{
		"title":    "测试表格批量",
		"modelRef": "site:seedream-4.5",
		"items": []map[string]any{
			{
				"rowId": "row_1",
				"item": map[string]any{
					"theme":  "雨夜街头拉面店",
					"style":  "CS-888",
					"layout": "CL-888",
				},
			},
		},
	})
	if rrSheet.Code != http.StatusForbidden {
		t.Fatalf("expected 403 asset_locked on sheet-jobs/start, got %d %s", rrSheet.Code, rrSheet.Body.String())
	}
	var sheetErr map[string]any
	_ = json.Unmarshal(rrSheet.Body.Bytes(), &sheetErr)
	if sheetErr["code"] != "asset_locked" || sheetErr["totalUnlockCost"] != float64(18) || sheetErr["canCashCover"] != true {
		t.Fatalf("expected combined style+layout cost=18 and canCashCover=true, got %s", rrSheet.Body.String())
	}

	// 1b. Canvas sheet-jobs/{id}/resume preflight blocks locked style on pending/failed rows.
	pausedSheet := &canvasSheetJob{
		canvasSheetJobData: canvasSheetJobData{
			ID:         "csj_resume_preflight",
			Title:      "断点续跑预检测试",
			ModelRef:   "site:seedream-4.5",
			Resolution: "1k",
			Status:     "paused",
			Items: []canvasSheetJobItem{
				{
					RowID:    "row_1",
					RowIndex: 1,
					Status:   "pending",
					Item: generateItem{
						Theme: "雨夜街头拉面店",
						Style: "CS-888",
					},
				},
			},
		},
		activeImgID: map[string]string{},
	}
	canvasSheetJobsMu.Lock()
	canvasSheetJobs[pausedSheet.ID] = pausedSheet
	canvasSheetJobsMu.Unlock()
	t.Cleanup(func() {
		canvasSheetJobsMu.Lock()
		delete(canvasSheetJobs, pausedSheet.ID)
		canvasSheetJobsMu.Unlock()
	})
	rrSheetResume := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/sheet-jobs/csj_resume_preflight/resume", map[string]any{})
	if rrSheetResume.Code != http.StatusForbidden || !strings.Contains(rrSheetResume.Body.String(), `"asset_locked"`) {
		t.Fatalf("expected 403 asset_locked on sheet-jobs/{id}/resume, got %d %s", rrSheetResume.Code, rrSheetResume.Body.String())
	}

	// 2. Canvas batch/start preflight blocks locked style.
	rrBatch := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/start", map[string]any{
		"title": "测试小红书批量",
		"visualConfig": map[string]any{
			"modelRef": "site:seedream-4.5",
			"style1":   "CS-888",
		},
		"items": []map[string]any{
			{"id": "tp_1", "topic": "周末露营清单", "enabled": true, "imageCount": 4},
		},
	})
	if rrBatch.Code != http.StatusForbidden || !strings.Contains(rrBatch.Body.String(), `"asset_locked"`) {
		t.Fatalf("expected 403 asset_locked on batch/start, got %d %s", rrBatch.Code, rrBatch.Body.String())
	}

	// 3. Canvas batch/autopilot preflight blocks locked style.
	rrAuto := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/autopilot", map[string]any{
		"count": 2,
		"batch": map[string]any{
			"title": "测试自动连跑",
			"visualConfig": map[string]any{
				"modelRef": "site:seedream-4.5",
				"style1":   "CS-888",
			},
			"items": []map[string]any{
				{"id": "tp_1", "topic": "高效晨间习惯", "enabled": true, "imageCount": 4},
			},
		},
	})
	if rrAuto.Code != http.StatusForbidden || !strings.Contains(rrAuto.Body.String(), `"asset_locked"`) {
		t.Fatalf("expected 403 asset_locked on batch/autopilot, got %d %s", rrAuto.Code, rrAuto.Body.String())
	}

	// 4. Canvas batch item /run & /retry preflight + structured tripCircuitBreakerErr preservation.
	runner := srv.xhsBatch()
	doc := &XHSBatchDoc{
		ID:            "xhsb_preflight_doc",
		Title:         "预检测试批次",
		Status:        "paused",
		StyleStrategy: StyleStrategySingle,
		VisualConfig: BatchVisualConfig{
			ModelRef: "site:seedream-4.5",
			Style1:   "CS-888",
		},
		Items: []BatchTopicItem{
			{ID: "tp_1", Index: 0, Topic: "城市漫步攻略", Enabled: true, Status: "pending", ImageCount: 3},
		},
	}
	runner.mu.Lock()
	if err := runner.saveDocLocked(doc); err != nil {
		runner.mu.Unlock()
		t.Fatalf("save batch doc: %v", err)
	}
	runner.mu.Unlock()

	rrResumeBatch := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/xhsb_preflight_doc/resume", map[string]any{})
	if rrResumeBatch.Code != http.StatusForbidden || !strings.Contains(rrResumeBatch.Body.String(), `"asset_locked"`) {
		t.Fatalf("expected 403 asset_locked on batch/{id}/resume, got %d %s", rrResumeBatch.Code, rrResumeBatch.Body.String())
	}
	rrRunTopic := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/xhsb_preflight_doc/items/tp_1/run", map[string]any{})
	if rrRunTopic.Code != http.StatusForbidden || !strings.Contains(rrRunTopic.Body.String(), `"asset_locked"`) {
		t.Fatalf("expected 403 asset_locked on items/{topicId}/run, got %d %s", rrRunTopic.Code, rrRunTopic.Body.String())
	}
	rrRetryTopic := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/batch/xhsb_preflight_doc/items/tp_1/retry", map[string]any{"stage": "images"})
	if rrRetryTopic.Code != http.StatusForbidden || !strings.Contains(rrRetryTopic.Body.String(), `"asset_locked"`) {
		t.Fatalf("expected 403 asset_locked on items/{topicId}/retry, got %d %s", rrRetryTopic.Code, rrRetryTopic.Body.String())
	}

	// Verify tripCircuitBreakerErr preserves PauseErrorCode/PauseErrorExtra & LastErrorCode/LastErrorExtra.
	lockApiErr := srv.preflightLockedResources(context.Background(), []string{"CS-888"}, nil)
	if lockApiErr == nil {
		t.Fatalf("expected non-nil preflight error for CS-888")
	}
	runner.tripCircuitBreakerErr("xhsb_preflight_doc", "tp_1", lockApiErr.Error(), "failed", lockApiErr)
	loaded, err := runner.loadDoc("xhsb_preflight_doc")
	if err != nil {
		t.Fatalf("load batch doc: %v", err)
	}
	if loaded.PauseErrorCode != "asset_locked" || loaded.LastErrorCode != "asset_locked" || loaded.Items[0].ErrorCode != "asset_locked" {
		t.Fatalf("expected structured error codes on batch & item, got pause=%q last=%q item=%q", loaded.PauseErrorCode, loaded.LastErrorCode, loaded.Items[0].ErrorCode)
	}
	if loaded.PauseErrorExtra == nil || loaded.PauseErrorExtra["totalUnlockCost"] != float64(10) {
		t.Fatalf("expected PauseErrorExtra totalUnlockCost=10, got %+v", loaded.PauseErrorExtra)
	}

	// 5. Novel autopilot start preflight blocks locked style before launching goroutine.
	rrImport := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title": "预检测试小说",
		"text":  "第一章 初遇\n夜雨落满青石板，少年林风撑伞走过长街，怀中紧握一枚泛着微光的古玉。",
	})
	if rrImport.Code != http.StatusOK {
		t.Fatalf("import novel book failed: %d %s", rrImport.Code, rrImport.Body.String())
	}
	var importOut struct {
		Book struct {
			ID string `json:"id"`
		} `json:"book"`
	}
	_ = json.Unmarshal(rrImport.Body.Bytes(), &importOut)
	if importOut.Book.ID == "" {
		t.Fatalf("expected imported book id, got %s", rrImport.Body.String())
	}

	rrNovelAuto := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/autopilot/start", map[string]any{
		"bookId":         importOut.Book.ID,
		"segmentIndices": []int{0},
		"style":          "CS-888",
		"imageModelRef":  "site:seedream-4.5",
	})
	if rrNovelAuto.Code != http.StatusForbidden || !strings.Contains(rrNovelAuto.Body.String(), `"asset_locked"`) {
		t.Fatalf("expected 403 asset_locked on novel/autopilot/start, got %d %s", rrNovelAuto.Code, rrNovelAuto.Body.String())
	}

	// Verify novelAutopilotSession snapshot exposes pauseErrorCode/lastErrorCode & extras.
	sessSnap := snapshotAutopilotSessionLocked(&novelAutopilotSession{
		ID:         "nas_test",
		Status:     "failed",
		Phase:      "failed",
		Error:      lockApiErr.Error(),
		ErrorCode:  lockApiErr.Code,
		ErrorExtra: lockApiErr.Extra,
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
	})
	if sessSnap["lastErrorCode"] != "asset_locked" || sessSnap["pauseErrorCode"] != "asset_locked" {
		t.Fatalf("expected autopilot snapshot to expose structured error codes, got %+v", sessSnap)
	}
	extraMap, _ := sessSnap["lastErrorExtra"].(map[string]any)
	if extraMap == nil || extraMap["totalUnlockCost"] != float64(10) {
		t.Fatalf("expected autopilot snapshot lastErrorExtra totalUnlockCost=10, got %+v", sessSnap["lastErrorExtra"])
	}
}
