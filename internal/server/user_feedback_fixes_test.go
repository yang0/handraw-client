package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func TestWorksBatchDeleteAndSiteHistoryDelete(t *testing.T) {
	var deletedID string
	var clearedAll atomic.Bool
	var scopeDenied atomic.Bool

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/studio/history/delete" && r.Method == http.MethodPost {
			if scopeDenied.Load() {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": "token_scope_denied", "error": "scope denied"})
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if all, _ := body["all"].(bool); all {
				clearedAll.Store(true)
			} else if id, _ := body["id"].(string); id != "" {
				deletedID = id
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		http.NotFound(w, r)
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	srv.Site = site.NewWithBase(mockSite.URL, "test")
	_ = secrets.Set(secrets.SiteToken, "hwt_test_token")
	h := srv.Handler()

	// Seed 2 local runs and batch delete them.
	for _, rid := range []string{"run_del_1", "run_del_2"} {
		dir := filepath.Join(t.TempDir(), rid)
		_ = os.MkdirAll(dir, 0o755)
		imgPath := filepath.Join(dir, "01.png")
		_ = os.WriteFile(imgPath, tinyPNG(t), 0o644)
		if err := srv.DB.InsertRun(&store.Run{ID: rid, Title: "历史 " + rid, Status: "done", Dir: dir}, []store.Image{{ID: "img_" + rid, RunID: rid, Idx: 0, Status: "done", Path: imgPath}}); err != nil {
			t.Fatal(err)
		}
	}

	rrBatch := doReq(t, h, srv.Token, http.MethodPost, "/api/works/batch-delete", map[string]any{
		"ids": []string{"run_del_1", "run_del_2"},
	})
	if rrBatch.Code != http.StatusOK {
		t.Fatalf("POST /api/works/batch-delete failed: %d %s", rrBatch.Code, rrBatch.Body.String())
	}
	var batchResp struct {
		OK      bool `json:"ok"`
		Deleted int  `json:"deleted"`
	}
	if err := json.Unmarshal(rrBatch.Body.Bytes(), &batchResp); err != nil || !batchResp.OK || batchResp.Deleted != 2 {
		t.Fatalf("unexpected batch delete response: %s", rrBatch.Body.String())
	}
	if _, err := srv.DB.GetRun("run_del_1"); err == nil {
		t.Fatalf("expected run_del_1 to be soft-deleted")
	}

	// Single site history delete proxies to /api/studio/history/delete.
	rrSiteDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/site/history/hist_42", nil)
	if rrSiteDel.Code != http.StatusOK || deletedID != "hist_42" {
		t.Fatalf("DELETE /api/site/history/hist_42 failed: code=%d id=%q body=%s", rrSiteDel.Code, deletedID, rrSiteDel.Body.String())
	}

	// Clear all site history.
	rrSiteClear := doReq(t, h, srv.Token, http.MethodDelete, "/api/site/history", nil)
	if rrSiteClear.Code != http.StatusOK || !clearedAll.Load() {
		t.Fatalf("DELETE /api/site/history failed: code=%d cleared=%v body=%s", rrSiteClear.Code, clearedAll.Load(), rrSiteClear.Body.String())
	}

	// When website has not yet allowed /api/studio/history/delete for desktop studio scope,
	// return clear guidance rather than raw scope error.
	scopeDenied.Store(true)
	rrDenied := doReq(t, h, srv.Token, http.MethodDelete, "/api/site/history/hist_99", nil)
	if rrDenied.Code != http.StatusForbidden || !strings.Contains(rrDenied.Body.String(), "暂未放行") {
		t.Fatalf("expected friendly 403 guidance on token_scope_denied, got %d %s", rrDenied.Code, rrDenied.Body.String())
	}
}

func TestArticlePlanForbidsTraditionalChineseAndUnrelatedWomen(t *testing.T) {
	simpMsgs := buildArticlePlanMessages("筑牢大地的未来", "层层阶梯边坡工程中，男性工程师站在平台俯瞰截水沟与锚索挡墙，以工程之力守护长远之安。", "both")
	if len(simpMsgs) < 2 {
		t.Fatalf("expected system+user messages")
	}
	sys, _ := simpMsgs[0].Content.(string)
	if !strings.Contains(sys, "严禁使用任何繁体字") {
		t.Fatalf("expected Simplified Chinese article plan to explicitly forbid Traditional Chinese, got: %s", sys)
	}
	if !strings.Contains(sys, "与文章无关的女性人物") {
		t.Fatalf("expected subject fidelity rule against unrelated women in article plan, got: %s", sys)
	}

	tradMsgs := buildArticlePlanMessages("築牢大地的未來", "這是一個關於邊坡防護與工程設計的實務筆記，記錄我們對長期安全的觀察與經驗。", "both")
	tradSys, _ := tradMsgs[0].Content.(string)
	if !strings.Contains(tradSys, "繁體中文") {
		t.Fatalf("expected Traditional Chinese article to preserve Traditional Chinese instructions, got: %s", tradSys)
	}
}
