package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func TestPublisherDevFallbackNeverWritesRepoDefaults(t *testing.T) {
	srv, _ := setupTestServer(t, "")

	// Simulate a dev repo working tree containing extensions/handraw-publisher/manifest.json
	// while appdir.Root()/extensions is blocked so EnsurePublisherExtension hits the wd fallback.
	fakeRepo := t.TempDir()
	repoExtDir := filepath.Join(fakeRepo, "extensions", "handraw-publisher")
	if err := os.MkdirAll(repoExtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoExtDir, "manifest.json"), []byte(`{"manifest_version":3,"name":"dev"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Block appdir.Root()/extensions by placing a regular file there.
	appExtPath := filepath.Join(appdir.Root(), "extensions")
	_ = os.RemoveAll(appExtPath)
	if err := os.WriteFile(appExtPath, []byte("block-dir-creation"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(appExtPath)

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(fakeRepo); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	dir, exists := srv.EnsurePublisherExtension()
	if !exists || !sameVaultPath(dir, repoExtDir) {
		t.Fatalf("expected fallback to repo extension dir %q, got (%q, %v)", repoExtDir, dir, exists)
	}
	if _, err := os.Stat(filepath.Join(repoExtDir, "defaults.json")); !os.IsNotExist(err) {
		t.Fatalf("EnsurePublisherExtension must NOT write defaults.json into repo source tree, stat err=%v", err)
	}
}

func TestPluginStaticTokenIsolation(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	if srv.PluginStaticToken == "" || srv.PluginStaticToken == srv.Token {
		t.Fatalf("expected distinct non-empty PluginStaticToken, got token=%q pluginStaticToken=%q", srv.Token, srv.PluginStaticToken)
	}

	// 1. GET /api/plugins exposes pluginStaticToken to authenticated host UI.
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/plugins", nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("GET /api/plugins failed: %d %s", rrList.Code, rrList.Body.String())
	}
	var listResp struct {
		PluginStaticToken string `json:"pluginStaticToken"`
	}
	if err := json.Unmarshal(rrList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.PluginStaticToken != srv.PluginStaticToken {
		t.Fatalf("pluginStaticToken = %q, want %q", listResp.PluginStaticToken, srv.PluginStaticToken)
	}

	// 2. Install & enable a sandboxed community plugin with a static HTML panel.
	plugDir := t.TempDir()
	manifest := `{"name":"static-tok-demo","version":"1.0.0","description":"test","handraw":{"id":"static-tok-demo","name":"Static Token Demo","entry":"index.html"}}`
	if err := os.WriteFile(filepath.Join(plugDir, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugDir, "index.html"), []byte("<!doctype html><p>plugin-panel-ok</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	rrInst := doReq(t, h, srv.Token, http.MethodPost, "/api/plugins/install", map[string]any{
		"source": plugDir,
		"enable": true,
	})
	if rrInst.Code != http.StatusOK {
		t.Fatalf("install plugin failed: %d %s", rrInst.Code, rrInst.Body.String())
	}

	rawReq := func(method, target string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:18520"+target, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 3. PluginStaticToken succeeds on GET /files/plugin/{id}/index.html?t=... (even with Origin: null from sandboxed iframe).
	rrAsset := rawReq(http.MethodGet, "/files/plugin/static-tok-demo/index.html?t="+srv.PluginStaticToken, map[string]string{
		"Origin": "null",
	})
	if rrAsset.Code != http.StatusOK || !strings.Contains(rrAsset.Body.String(), "plugin-panel-ok") {
		t.Fatalf("expected 200 on /files/plugin/ with PluginStaticToken, got %d %s", rrAsset.Code, rrAsset.Body.String())
	}

	// 4. Non-GET method on /files/plugin/ with PluginStaticToken must be rejected.
	if rrPost := rawReq(http.MethodPost, "/files/plugin/static-tok-demo/index.html?t="+srv.PluginStaticToken, nil); rrPost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on POST /files/plugin/ with PluginStaticToken, got %d", rrPost.Code)
	}

	// 5. Unauthenticated GET /files/plugin/ without token must be rejected.
	if rrNoTok := rawReq(http.MethodGet, "/files/plugin/static-tok-demo/index.html", nil); rrNoTok.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on unauthenticated /files/plugin/, got %d", rrNoTok.Code)
	}

	// 6. PluginStaticToken MUST NEVER authorize /api/* or /files/local!
	secretImg := filepath.Join(settings.Get().WorksDir, "secret.png")
	_ = os.MkdirAll(filepath.Dir(secretImg), 0o755)
	_ = os.WriteFile(secretImg, []byte("PNGDATA"), 0o644)

	forbiddenTargets := []struct {
		method  string
		path    string
		headers map[string]string
	}{
		{http.MethodGet, "/api/settings?t=" + srv.PluginStaticToken, nil},
		{http.MethodGet, "/api/plugins?t=" + srv.PluginStaticToken, nil},
		{http.MethodGet, "/api/settings", map[string]string{"X-Handraw-Token": srv.PluginStaticToken}},
		{http.MethodPost, "/api/plugins/static-tok-demo/call", map[string]string{"X-Handraw-Token": srv.PluginStaticToken}},
		{http.MethodGet, "/files/local?p=" + secretImg + "&t=" + srv.PluginStaticToken, nil},
	}
	for _, tc := range forbiddenTargets {
		rec := rawReq(tc.method, tc.path, tc.headers)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s with PluginStaticToken returned %d, want 403 Forbidden", tc.method, tc.path, rec.Code)
		}
	}
}

func TestTopicEditorOutcomesStrictIsolation(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	edA := &TopicEditorDoc{ID: "te_iso_a", Name: "主编A", Platform: "xiaohongshu"}
	edB := &TopicEditorDoc{ID: "te_iso_b", Name: "主编B", Platform: "xiaohongshu"}
	if err := srv.saveTopicEditor(edA); err != nil {
		t.Fatal(err)
	}
	if err := srv.saveTopicEditor(edB); err != nil {
		t.Fatal(err)
	}

	insertOutcomeRun := func(id, title string, meta map[string]any) {
		raw, _ := json.Marshal(meta)
		if err := srv.DB.InsertRun(&store.Run{
			ID:     id,
			Title:  title,
			Mode:   "series",
			Status: "done",
			Meta:   raw,
			Recipe: json.RawMessage(`{"styleIds":["FA-002"],"layoutId":"IG-003"}`),
		}, nil); err != nil {
			t.Fatalf("InsertRun(%s): %v", id, err)
		}
	}

	insertOutcomeRun("run_ed_a", "主编A专属爆款", map[string]any{
		"topicMeta": map[string]any{"editorId": "te_iso_a", "patternName": "A母版"},
		"outcome":   map[string]any{"rating": "hot", "likes": 880},
	})
	insertOutcomeRun("run_ed_b", "主编B异构爆款", map[string]any{
		"topicMeta": map[string]any{"editorId": "te_iso_b", "patternName": "B母版"},
		"outcome":   map[string]any{"rating": "hot", "likes": 990},
	})
	insertOutcomeRun("run_unassigned", "无归属野生作品", map[string]any{
		"outcome": map[string]any{"rating": "hot", "likes": 1200},
	})
	insertOutcomeRun("run_reassigned_to_a", "改绑回流到主编A的作品", map[string]any{
		"topicMeta": map[string]any{"editorId": "te_iso_a"},
		"outcome":   map[string]any{"rating": "good", "topicEditorId": "te_iso_b", "likes": 320},
	})

	gotA := srv.collectRecentWorkOutcomes("te_iso_a", 16)
	if len(gotA) != 2 {
		t.Fatalf("editor A outcomes len = %d, want 2: %+v", len(gotA), gotA)
	}
	for _, oc := range gotA {
		if oc.RunID != "run_ed_a" && oc.RunID != "run_reassigned_to_a" {
			t.Fatalf("editor A polluted with unexpected run %q (%s)", oc.RunID, oc.Title)
		}
	}

	gotB := srv.collectRecentWorkOutcomes("te_iso_b", 16)
	if len(gotB) != 1 || gotB[0].RunID != "run_ed_b" {
		t.Fatalf("editor B outcomes = %+v, want only run_ed_b", gotB)
	}

	if gotEmpty := srv.collectRecentWorkOutcomes("", 16); len(gotEmpty) != 0 {
		t.Fatalf("empty editorID outcomes = %+v, want empty", gotEmpty)
	}

	rrGetA := doReq(t, h, srv.Token, http.MethodGet, "/api/topic-editors/te_iso_a", nil)
	if rrGetA.Code != http.StatusOK {
		t.Fatalf("GET /api/topic-editors/te_iso_a failed: %d %s", rrGetA.Code, rrGetA.Body.String())
	}
	bodyStr := rrGetA.Body.String()
	if !strings.Contains(bodyStr, "主编A专属爆款") || strings.Contains(bodyStr, "主编B异构爆款") || strings.Contains(bodyStr, "无归属野生作品") {
		t.Fatalf("GET /api/topic-editors/te_iso_a leaked foreign outcomes: %s", bodyStr)
	}
}

func TestWorkPatchLinkAndUnlinkDistilledTopicEditor(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	ed := &TopicEditorDoc{ID: "ed_1", Name: "测试主编1", Platform: "xiaohongshu"}
	if err := srv.saveTopicEditor(ed); err != nil {
		t.Fatal(err)
	}

	if err := srv.DB.InsertRun(&store.Run{
		ID:     "run_unlink_ed_1",
		Title:  "日常生图复盘解绑测试",
		Mode:   "single",
		Status: "done",
		Meta:   json.RawMessage(`{}`),
		Recipe: json.RawMessage(`{"styleIds":["FA-002"]}`),
	}, nil); err != nil {
		t.Fatalf("InsertRun: %v", err)
	}

	// 1. Rate the work + link editorId="ed_1".
	rrLink := doReq(t, h, srv.Token, http.MethodPatch, "/api/works/run_unlink_ed_1", map[string]any{
		"topicMeta": map[string]any{
			"editorId":    "ed_1",
			"editorName":  "测试主编1",
			"patternName": "反差图解卡",
		},
		"outcome": map[string]any{
			"rating":        "hot",
			"likes":         520,
			"topicEditorId": "ed_1",
		},
	})
	if rrLink.Code != http.StatusOK {
		t.Fatalf("PATCH link editor failed: %d %s", rrLink.Code, rrLink.Body.String())
	}
	if got := srv.collectRecentWorkOutcomes("ed_1", 16); len(got) != 1 || got[0].RunID != "run_unlink_ed_1" {
		t.Fatalf("expected run_unlink_ed_1 in ed_1 outcomes after linking, got %+v", got)
	}

	// 2. PATCH unlink with topicMeta: null and outcome.topicEditorId: "".
	rrUnlink := doReq(t, h, srv.Token, http.MethodPatch, "/api/works/run_unlink_ed_1", map[string]any{
		"topicMeta": nil,
		"outcome": map[string]any{
			"rating":        "hot",
			"likes":         520,
			"topicEditorId": "",
		},
	})
	if rrUnlink.Code != http.StatusOK {
		t.Fatalf("PATCH unlink editor failed: %d %s", rrUnlink.Code, rrUnlink.Body.String())
	}

	// 3. GET /api/works/{id} confirms outcome.topicEditorId == "" and meta.topicMeta has no editorId.
	rrGet := doReq(t, h, srv.Token, http.MethodGet, "/api/works/run_unlink_ed_1", nil)
	if rrGet.Code != http.StatusOK {
		t.Fatalf("GET /api/works/run_unlink_ed_1 failed: %d %s", rrGet.Code, rrGet.Body.String())
	}
	var getResp struct {
		Run struct {
			Meta map[string]any `json:"meta"`
		} `json:"run"`
	}
	if err := json.Unmarshal(rrGet.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("decode GET /api/works response: %v", err)
	}
	ocMap, _ := getResp.Run.Meta["outcome"].(map[string]any)
	if ocMap == nil || asString(ocMap["rating"]) != "hot" {
		t.Fatalf("expected outcome.rating=hot preserved after unlink, got %#v", getResp.Run.Meta)
	}
	if gotEdID := strings.TrimSpace(asString(ocMap["topicEditorId"])); gotEdID != "" {
		t.Fatalf("outcome.topicEditorId = %q after unlink, want empty", gotEdID)
	}
	if tmMap, ok := getResp.Run.Meta["topicMeta"].(map[string]any); ok {
		if gotTMEd := strings.TrimSpace(asString(tmMap["editorId"])); gotTMEd != "" {
			t.Fatalf("meta.topicMeta.editorId = %q after unlink, want empty (%#v)", gotTMEd, tmMap)
		}
		if gotTMName := strings.TrimSpace(asString(tmMap["editorName"])); gotTMName != "" {
			t.Fatalf("meta.topicMeta.editorName = %q after unlink, want empty (%#v)", gotTMName, tmMap)
		}
	}
	if got := srv.collectRecentWorkOutcomes("ed_1", 16); len(got) != 0 {
		t.Fatalf("expected 0 outcomes for ed_1 after unlink, got %+v", got)
	}

	// 4. Also verify frontend works.js payload shape (empty topicMeta map + meta.topicMeta=null when no patternName remains).
	if err := srv.DB.InsertRun(&store.Run{
		ID:     "run_unlink_ed_2",
		Title:  "无母版日常作品解绑",
		Mode:   "single",
		Status: "done",
		Meta:   json.RawMessage(`{"topicMeta":{"editorId":"ed_1","editorName":"测试主编1"},"outcome":{"rating":"hot","topicEditorId":"ed_1"}}`),
		Recipe: json.RawMessage(`{}`),
	}, nil); err != nil {
		t.Fatalf("InsertRun 2: %v", err)
	}
	rrUnlink2 := doReq(t, h, srv.Token, http.MethodPatch, "/api/works/run_unlink_ed_2", map[string]any{
		"topicMeta": map[string]any{},
		"meta": map[string]any{
			"topicMeta": nil,
		},
		"outcome": map[string]any{
			"rating":        "hot",
			"topicEditorId": "",
		},
	})
	if rrUnlink2.Code != http.StatusOK {
		t.Fatalf("PATCH unlink 2 failed: %d %s", rrUnlink2.Code, rrUnlink2.Body.String())
	}
	rrGet2 := doReq(t, h, srv.Token, http.MethodGet, "/api/works/run_unlink_ed_2", nil)
	var getResp2 struct {
		Run struct {
			Meta map[string]any `json:"meta"`
		} `json:"run"`
	}
	if err := json.Unmarshal(rrGet2.Body.Bytes(), &getResp2); err != nil {
		t.Fatal(err)
	}
	if _, exists := getResp2.Run.Meta["topicMeta"]; exists {
		t.Fatalf("expected empty meta.topicMeta key deleted after unlink, got %#v", getResp2.Run.Meta)
	}
	ocMap2, _ := getResp2.Run.Meta["outcome"].(map[string]any)
	if gotEdID := strings.TrimSpace(asString(ocMap2["topicEditorId"])); gotEdID != "" {
		t.Fatalf("outcome.topicEditorId = %q on run_unlink_ed_2, want empty", gotEdID)
	}
}

func TestFFmpegCrossPlatformDiscoveryAndSelfHealingRetry(t *testing.T) {
	missLookPath := func(string) (string, error) {
		return "", exec.ErrNotFound
	}

	// 1. macOS Finder .app fallback: discovers /opt/homebrew/bin and /usr/local/bin.
	optHB := t.TempDir()
	usrLocal := t.TempDir()
	hbFFmpeg := filepath.Join(optHB, "ffmpeg")
	ulFFprobe := filepath.Join(usrLocal, "ffprobe")
	if err := os.WriteFile(hbFFmpeg, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ulFFprobe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	darwinDirs := []string{optHB, usrLocal}

	gotDarwinFF, err := resolveExternalMediaToolWith("darwin", t.TempDir(), "", darwinDirs, missLookPath, "ffmpeg")
	if err != nil || gotDarwinFF != hbFFmpeg {
		t.Fatalf("darwin homebrew ffmpeg got (%q, %v), want %q", gotDarwinFF, err, hbFFmpeg)
	}
	gotDarwinProbe, err := resolveExternalMediaToolWith("darwin", t.TempDir(), "", darwinDirs, missLookPath, "ffprobe")
	if err != nil || gotDarwinProbe != ulFFprobe {
		t.Fatalf("darwin /usr/local/bin ffprobe got (%q, %v), want %q", gotDarwinProbe, err, ulFFprobe)
	}

	// 2. Windows WinGet fallback: discovers WinGet\Links first, then WinGet\Packages.
	fakeLocalAppData := t.TempDir()
	pkgBinDir := filepath.Join(
		fakeLocalAppData,
		"Microsoft", "WinGet", "Packages",
		"Gyan.FFmpeg.Shared_Microsoft.Winget.Source_8wekyb3d8bbwe",
		"ffmpeg-7.1-full_build-shared", "bin",
	)
	if err := os.MkdirAll(pkgBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pkgFFmpeg := filepath.Join(pkgBinDir, "ffmpeg.exe")
	if err := os.WriteFile(pkgFFmpeg, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	gotWinPkg, err := resolveExternalMediaToolWith("windows", t.TempDir(), fakeLocalAppData, nil, missLookPath, "ffmpeg")
	if err != nil || gotWinPkg != pkgFFmpeg {
		t.Fatalf("windows WinGet Packages fallback got (%q, %v), want %q", gotWinPkg, err, pkgFFmpeg)
	}

	linksDir := filepath.Join(fakeLocalAppData, "Microsoft", "WinGet", "Links")
	if err := os.MkdirAll(linksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linksFFmpeg := filepath.Join(linksDir, "ffmpeg.exe")
	if err := os.WriteFile(linksFFmpeg, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	gotWinLink, err := resolveExternalMediaToolWith("windows", t.TempDir(), fakeLocalAppData, nil, missLookPath, "ffmpeg")
	if err != nil || gotWinLink != linksFFmpeg {
		t.Fatalf("windows WinGet Links priority got (%q, %v), want %q", gotWinLink, err, linksFFmpeg)
	}

	// 3. ensureFFmpeg retries after transient install failure and caches ONLY verified binary path.
	ffmpegMu.Lock()
	origCached := ffmpegCachedPath
	origResolve := resolveFFmpegFn
	origInstall := runFFmpegInstall
	ffmpegCachedPath = ""
	ffmpegMu.Unlock()
	defer func() {
		ffmpegMu.Lock()
		ffmpegCachedPath = origCached
		resolveFFmpegFn = origResolve
		runFFmpegInstall = origInstall
		ffmpegMu.Unlock()
	}()

	installedBin := filepath.Join(t.TempDir(), "ffmpeg-bin")
	installCalls := 0
	shouldFailInstall := true

	resolveFFmpegFn = func(toolName string) (string, error) {
		if st, sErr := os.Stat(installedBin); sErr == nil && !st.IsDir() {
			return installedBin, nil
		}
		return "", exec.ErrNotFound
	}
	runFFmpegInstall = func(ctx context.Context) ([]byte, error) {
		installCalls++
		if shouldFailInstall {
			return []byte("network timeout"), errors.New("exit status 1")
		}
		if wErr := os.WriteFile(installedBin, []byte("BIN"), 0o755); wErr != nil {
			return nil, wErr
		}
		return []byte("installed"), nil
	}

	// First call fails -> must return error and NOT permanently poison subsequent calls.
	if err := ensureFFmpeg(context.Background()); err == nil || !strings.Contains(err.Error(), "network timeout") {
		t.Fatalf("expected first ensureFFmpeg to fail with network timeout, got %v", err)
	}
	if installCalls != 1 {
		t.Fatalf("installCalls = %d, want 1", installCalls)
	}

	// Second call succeeds -> retries installer, locates binary, and caches path.
	shouldFailInstall = false
	if err := ensureFFmpeg(context.Background()); err != nil {
		t.Fatalf("expected second ensureFFmpeg retry to succeed, got %v", err)
	}
	if installCalls != 2 {
		t.Fatalf("installCalls = %d, want 2", installCalls)
	}

	// Third call hits verified cached path without invoking installer again.
	if err := ensureFFmpeg(context.Background()); err != nil {
		t.Fatalf("expected cached ensureFFmpeg to succeed, got %v", err)
	}
	if installCalls != 2 {
		t.Fatalf("expected cached path to skip installer, installCalls = %d", installCalls)
	}

	// If cached binary disappears from disk, cache self-invalidates and re-installs cleanly.
	_ = os.Remove(installedBin)
	if err := ensureFFmpeg(context.Background()); err != nil {
		t.Fatalf("expected ensureFFmpeg after binary removal to self-heal, got %v", err)
	}
	if installCalls != 3 {
		t.Fatalf("expected installer re-run after binary removal, installCalls = %d, want 3", installCalls)
	}
}

func TestArticleVaultAndNovelAtomicWrites(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	vaultDir := t.TempDir()
	_, err := settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		st.ArticleVaultDirs = []string{vaultDir}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Write & overwrite a manuscript via PUT /api/article/vault/file.
	rr1 := doReq(t, h, srv.Token, http.MethodPut, "/api/article/vault/file", map[string]any{
		"path":    "notes/atomic-manuscript.md",
		"content": "# 初稿\n\n第一版内容。",
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("initial vault write failed: %d %s", rr1.Code, rr1.Body.String())
	}
	rr2 := doReq(t, h, srv.Token, http.MethodPut, "/api/article/vault/file", map[string]any{
		"path":    "notes/atomic-manuscript.md",
		"content": "# 定稿\n\n原子落盘更新后的完整内容。",
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("second vault write failed: %d %s", rr2.Code, rr2.Body.String())
	}

	noteAbs := filepath.Join(vaultDir, "notes", "atomic-manuscript.md")
	rawNote, err := os.ReadFile(noteAbs)
	if err != nil || !strings.Contains(string(rawNote), "原子落盘更新后的完整内容") {
		t.Fatalf("unexpected manuscript content: err=%v body=%q", err, string(rawNote))
	}
	if _, err := os.Stat(noteAbs + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("leftover .tmp file found after atomic write: %v", err)
	}
}
