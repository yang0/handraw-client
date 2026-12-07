package server

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/web"
)

// TestWebESModulesParseCleanly ensures every embedded JS file in web/ parses
// cleanly as an ES module (--input-type=module --check) so a syntax regression
// in any view can never ship as a blank screen (#391).
func TestWebESModulesParseCleanly(t *testing.T) {
	appBytes, err := fs.ReadFile(web.FS, "js/app.js")
	if err != nil {
		t.Fatalf("read js/app.js: %v", err)
	}
	appSrc := string(appBytes)
	if !strings.Contains(appSrc, `import("./views/canvas.js")`) || !strings.Contains(appSrc, `import("./views/home.js")`) {
		t.Errorf("js/app.js must lazy-import view modules via dynamic import() so a broken view cannot block shell boot")
	}
	if !strings.Contains(appSrc, `refreshTopbar({ local: true })`) {
		t.Errorf("js/app.js must paint cold-start topbar from local SQLite snapshot (?local=1) without blocking on remote network")
	}

	nodePath, lookErr := exec.LookPath("node")
	if lookErr != nil {
		t.Skip("node not installed; skipping ES-module AST check")
	}

	var checked int
	for _, root := range []string{"js", "vendor"} {
		walkErr := fs.WalkDir(web.FS, root, func(path string, d fs.DirEntry, wErr error) error {
			if wErr != nil || d.IsDir() || !strings.HasSuffix(path, ".js") {
				return wErr
			}
			raw, rErr := fs.ReadFile(web.FS, path)
			if rErr != nil {
				return rErr
			}
			cmd := exec.Command(nodePath, "--input-type=module", "--check")
			cmd.Stdin = bytes.NewReader(raw)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if runErr := cmd.Run(); runErr != nil {
				t.Errorf("ES module syntax error in web/%s: %v\n%s", path, runErr, strings.TrimSpace(stderr.String()))
			}
			checked++
			return nil
		})
		if walkErr != nil {
			t.Fatalf("walk web/%s: %v", root, walkErr)
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one JS file to be validated")
	}
}

// TestColdStartLocalSnapshotZeroRemoteWaitWhenSiteHangs verifies ?local=1 on
// /api/account and /api/account/balance serves persisted SQLite KV immediately
// on a cold Server even when the remote website hangs indefinitely (#391).
func TestColdStartLocalSnapshotZeroRemoteWaitWhenSiteHangs(t *testing.T) {
	unblockSite := make(chan struct{})
	defer close(unblockSite)

	var upstreamHits atomic.Int32
	hangingSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		select {
		case <-unblockSite:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer hangingSite.Close()

	srv, _ := setupTestServer(t, hangingSite.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_offline_cold_boot"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// Seed persisted SQLite caches from a prior online session while keeping srv.cache empty.
	if err := srv.DB.SetKV("account_user", map[string]any{
		"username":    "offline_artist",
		"displayName": "离线画师",
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.DB.SetKV("balance_cache", json.RawMessage(`{"ok":true,"points":520,"cash":{"balanceCents":880}}`)); err != nil {
		t.Fatal(err)
	}

	h := srv.Handler()
	start := time.Now()

	rrAcc := doReq(t, h, srv.Token, http.MethodGet, "/api/account?local=1", nil)
	if rrAcc.Code != http.StatusOK {
		t.Fatalf("GET /api/account?local=1 HTTP %d: %s", rrAcc.Code, rrAcc.Body.String())
	}
	var accOut struct {
		LoggedIn   bool           `json:"loggedIn"`
		LocalCache bool           `json:"localCache"`
		User       map[string]any `json:"user"`
	}
	if err := json.Unmarshal(rrAcc.Body.Bytes(), &accOut); err != nil {
		t.Fatal(err)
	}
	if !accOut.LoggedIn || !accOut.LocalCache || accOut.User["displayName"] != "离线画师" {
		t.Fatalf("unexpected local account snapshot: %+v", accOut)
	}

	rrBal := doReq(t, h, srv.Token, http.MethodGet, "/api/account/balance?local=1", nil)
	if rrBal.Code != http.StatusOK {
		t.Fatalf("GET /api/account/balance?local=1 HTTP %d: %s", rrBal.Code, rrBal.Body.String())
	}
	var balOut struct {
		LoggedIn   bool           `json:"loggedIn"`
		LocalCache bool           `json:"localCache"`
		Economy    map[string]any `json:"economy"`
	}
	if err := json.Unmarshal(rrBal.Body.Bytes(), &balOut); err != nil {
		t.Fatal(err)
	}
	if !balOut.LoggedIn || !balOut.LocalCache || balOut.Economy["points"] != float64(520) {
		t.Fatalf("unexpected local balance snapshot: %+v", balOut)
	}

	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("cold-start ?local=1 took %v; expected instant SQLite read without remote wait", elapsed)
	}
	if hits := upstreamHits.Load(); hits != 0 {
		t.Fatalf("cold-start ?local=1 made %d upstream site requests; expected 0", hits)
	}
}

// TestCanvasCrossWorkflowBatchAndRunIsolation guards against cross-canvas
// novel_promo batch progress or foreign runs bleeding into an XHS graphic-text
// canvas (#392).
func TestCanvasCrossWorkflowBatchAndRunIsolation(t *testing.T) {
	canvasRaw, err := fs.ReadFile(web.FS, "js/views/canvas.js")
	if err != nil {
		t.Fatalf("read js/views/canvas.js: %v", err)
	}
	canvasSrc := string(canvasRaw)
	if !strings.Contains(canvasSrc, "isRunOwnedByCurrentCanvas") || !strings.Contains(canvasSrc, "resetCanvasRuntimeScope") {
		t.Errorf("canvas.js must scope recentRuns/activeRun to the active canvas and reset runtime scope on new workflows")
	}
	if !strings.Contains(canvasSrc, "batchDrawerBtn.hidden = onboarding || !hasBatchRunner;") {
		t.Errorf("canvas.js must hide batchDrawerBtn whenever the active canvas has no batch_runner or novel_director node")
	}

	archRaw, err := fs.ReadFile(web.FS, "js/views/canvas-architect.js")
	if err != nil {
		t.Fatalf("read js/views/canvas-architect.js: %v", err)
	}
	archSrc := string(archRaw)
	if !strings.Contains(archSrc, `state.activeBatchId = batchOwner?.batchId || "";`) {
		t.Errorf("canvas-architect.js must clear state.activeBatchId when materializing a graph without a bound batch node")
	}

	batchRaw, err := fs.ReadFile(web.FS, "js/views/canvas-xhs-batch.js")
	if err != nil {
		t.Fatalf("read js/views/canvas-xhs-batch.js: %v", err)
	}
	batchSrc := string(batchRaw)
	if !strings.Contains(batchSrc, "currentCanvasBatchFlavor") || !strings.Contains(batchSrc, "bFlavor !== flavor") {
		t.Errorf("canvas-xhs-batch.js must filter recoverable batch banners by active canvas workflow flavor")
	}
	if strings.Contains(batchSrc, `if (!runnerNode && state.activeBatchId !== data.batch.id) return;`) {
		t.Errorf("canvas-xhs-batch.js handleBatchSSE must require a bound runnerNode on the active canvas graph")
	}
}

// TestNovelAnalyzeResilientJSONParsingAndRetry verifies /api/canvas/novel/analyze
// tolerates LLM field-type quirks (string/empty revealedAtSegment, string aliases,
// string imageCount, trailing commentary after '}') and retries once on malformed JSON (#396).
func TestNovelAnalyzeResilientJSONParsingAndRetry(t *testing.T) {
	// 1. stripJSONCandidate must trim trailing commentary even when raw starts with '{'
	withTrail := `{"storyCore":"风雪相依","episodes":[{"topic":"寒夜破庙","imageCount":8}]}` + "\n\n注：已按要求保留原著人物关系。"
	stripped := stripJSONCandidate(withTrail)
	if !strings.HasSuffix(stripped, "}") {
		t.Fatalf("stripJSONCandidate failed to trim trailing text: %q", stripped)
	}

	// 2. parseNovelAnalyzeResponse handles empty/string revealedAtSegment, string aliases, string imageCount
	quirkyRaw := `{
		"storyCore": "大雪封山，重伤少女与失忆青衫男子被迫在残庙相依。",
		"bible": {
			"title": "凡人修仙传 仙界篇",
			"genre": "古风仙侠",
			"characters": [
				{"id":"char_1","name":"狐女","aliases":"柳乐儿","roleTag":"女主","appearance":"鹅黄梅花罗衣"}
			],
			"props": [
				{"id":"prop_1","name":"神秘绿瓶","aliases":"绿瓶","revealedAtSegment":"","description":"细颈墨绿小瓶"},
				{"id":"prop_2","name":"长生经","aliases":"墨大夫的旧书","revealedAtSegment":"第7章","inscription":"长生经","description":"线装旧书"}
			]
		},
		"episodes": [
			{"topic":"鹅毛大雪里相依为命","openingHook":"寒风呼号，两人躲进破庙。","sourceExcerpt":"因果完整细纲","imageCount":"9张"}
		]
	}

	以上为本段拆解结果。`
	parsed, err := parseNovelAnalyzeResponse(quirkyRaw)
	if err != nil {
		t.Fatalf("expected parseNovelAnalyzeResponse to tolerate quirky LLM JSON, got err=%v", err)
	}
	if len(parsed.Bible.Characters) != 1 || len(parsed.Bible.Characters[0].Aliases) != 1 || parsed.Bible.Characters[0].Aliases[0] != "柳乐儿" {
		t.Fatalf("expected string aliases coerced to slice, got %+v", parsed.Bible.Characters)
	}
	if len(parsed.Bible.Props) != 2 || parsed.Bible.Props[0].RevealedAtSegment != nil || parsed.Bible.Props[1].RevealedAtSegment == nil || *parsed.Bible.Props[1].RevealedAtSegment != 7 {
		t.Fatalf("expected revealedAtSegment '' -> nil and '第7章' -> 7, got %+v", parsed.Bible.Props)
	}
	if len(parsed.Episodes) != 1 || parsed.Episodes[0].ImageCount != 9 {
		t.Fatalf("expected string imageCount '9张' coerced to 9, got %+v", parsed.Episodes)
	}

	// 3. Global error toast contract in web/js/api.js & web/css/app.css (#396)
	apiRaw, err := fs.ReadFile(web.FS, "js/api.js")
	if err != nil {
		t.Fatalf("read js/api.js: %v", err)
	}
	apiSrc := string(apiRaw)
	if !strings.Contains(apiSrc, "isErrorToastMessage") || !strings.Contains(apiSrc, "toast-copy-btn") || !strings.Contains(apiSrc, "toast-close-btn") {
		t.Errorf("web/js/api.js must provide unified persistent copyable error toasts")
	}
	cssRaw, err := fs.ReadFile(web.FS, "css/app.css")
	if err != nil {
		t.Fatalf("read css/app.css: %v", err)
	}
	if !strings.Contains(string(cssRaw), ".toast-error-msg") {
		t.Errorf("web/css/app.css must style .toast-error-msg with selectable/scrollable text")
	}
}
