package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

type mockSaveHost struct {
	saveTarget   string
	pickDir      string
	saveCalled   bool
	lastName     string
	openedPaths  []string
}

func (m *mockSaveHost) OpenURL(string) error                   { return nil }
func (m *mockSaveHost) OpenPath(p string) error {
	m.openedPaths = append(m.openedPaths, p)
	return nil
}
func (m *mockSaveHost) CopyImage(string) error                 { return nil }
func (m *mockSaveHost) CopyFile(string) error                  { return nil }
func (m *mockSaveHost) CopyText(string) error                  { return nil }
func (m *mockSaveHost) StartFileDrag(string) (bool, error)     { return false, nil }
func (m *mockSaveHost) ShowMain()                              {}
func (m *mockSaveHost) HideQuick()                             {}
func (m *mockSaveHost) Restart()                               {}
func (m *mockSaveHost) Quit()                                  {}
func (m *mockSaveHost) SetHotkey(string) error                 { return nil }
func (m *mockSaveHost) SetAutoStart(bool) error                { return nil }
func (m *mockSaveHost) PickDirectory() (string, error)         { return m.pickDir, nil }
func (m *mockSaveHost) SaveFile(name, _ string) (string, error) {
	m.saveCalled = true
	m.lastName = name
	return m.saveTarget, nil
}

func TestImageSaveAsDownloadsBatchAndSecurity(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	worksDir := settings.Get().WorksDir
	if err := os.MkdirAll(worksDir, 0o755); err != nil {
		t.Fatalf("mkdir works: %v", err)
	}
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1, 2, 3}
	src1 := filepath.Join(worksDir, "gen_01.png")
	src2 := filepath.Join(worksDir, "gen_02.png")
	if err := os.WriteFile(src1, pngBytes, 0o644); err != nil {
		t.Fatalf("write src1: %v", err)
	}
	if err := os.WriteFile(src2, pngBytes, 0o644); err != nil {
		t.Fatalf("write src2: %v", err)
	}

	outDir := t.TempDir()
	dlDir := t.TempDir()
	prevDL := userDownloadsDirOverride
	userDownloadsDirOverride = dlDir
	t.Cleanup(func() { userDownloadsDirOverride = prevDL })

	host := &mockSaveHost{saveTarget: filepath.Join(outDir, "custom_out"), pickDir: filepath.Join(outDir, "batch")}
	srv.Host = host

	// 1. Save As appends missing extension and copies bytes
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save", map[string]any{
		"path":  src1,
		"title": "越在意，越失去",
		"mode":  "save_as",
	})
	if rr.Code != 200 {
		t.Fatalf("save_as failed: %d %s", rr.Code, rr.Body.String())
	}
	if !host.saveCalled || host.lastName != "越在意，越失去.png" {
		t.Fatalf("unexpected default save filename: called=%v name=%q", host.saveCalled, host.lastName)
	}
	gotBytes, err := os.ReadFile(filepath.Join(outDir, "custom_out.png"))
	if err != nil || len(gotBytes) != len(pngBytes) {
		t.Fatalf("expected saved file with matching bytes: err=%v len=%d", err, len(gotBytes))
	}

	// 2. Canceled Save As returns canceled=true without error
	host.saveTarget = ""
	rrCancel := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save", map[string]any{
		"path": src1,
		"mode": "save_as",
	})
	if rrCancel.Code != 200 {
		t.Fatalf("canceled save_as failed: %d %s", rrCancel.Code, rrCancel.Body.String())
	}
	var cancelResp map[string]any
	_ = json.Unmarshal(rrCancel.Body.Bytes(), &cancelResp)
	if cancelResp["canceled"] != true {
		t.Fatalf("expected canceled=true, got %+v", cancelResp)
	}

	// 3. Quick save to Downloads deduplicates filename on second save
	rrDL1 := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save", map[string]any{
		"path":  src1,
		"title": "手绘小猫",
		"mode":  "downloads",
	})
	rrDL2 := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save", map[string]any{
		"path":  src1,
		"title": "手绘小猫",
		"mode":  "downloads",
	})
	if rrDL1.Code != 200 || rrDL2.Code != 200 {
		t.Fatalf("downloads save failed: %d %d", rrDL1.Code, rrDL2.Code)
	}
	if _, err := os.Stat(filepath.Join(dlDir, "手绘小猫.png")); err != nil {
		t.Fatalf("expected first download file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dlDir, "手绘小猫 (2).png")); err != nil {
		t.Fatalf("expected deduplicated second download file: %v", err)
	}

	// 4. Batch save copies all items to picked directory
	rrBatch := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save-batch", map[string]any{
		"mode": "pick_dir",
		"items": []map[string]any{
			{"path": src1, "title": "第一张"},
			{"path": src2, "title": "第二张"},
		},
	})
	if rrBatch.Code != 200 {
		t.Fatalf("save-batch failed: %d %s", rrBatch.Code, rrBatch.Body.String())
	}
	if _, err := os.Stat(filepath.Join(outDir, "batch", "01_第一张.png")); err != nil {
		t.Fatalf("missing batch file 1: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "batch", "02_第二张.png")); err != nil {
		t.Fatalf("missing batch file 2: %v", err)
	}

	// 5. Security: path outside allowed roots must be rejected with 403
	outside := filepath.Join(t.TempDir(), "secret.png")
	_ = os.WriteFile(outside, pngBytes, 0o644)
	rrSec := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save", map[string]any{
		"path": outside,
		"mode": "downloads",
	})
	if rrSec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outside path, got %d %s", rrSec.Code, rrSec.Body.String())
	}
}

func TestImageSaveBatchUnifiedModesAndDownload(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	curNow := time.Date(2026, 4, 20, 10, 30, 45, 0, time.Local)
	srv.nowFn = func() time.Time { return curNow }

	worksDir := settings.Get().WorksDir
	runDir1 := filepath.Join(worksDir, "batch_test", "run1")
	runDir2 := filepath.Join(worksDir, "batch_test", "run2")
	if err := os.MkdirAll(runDir1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(runDir2, 0o755); err != nil {
		t.Fatal(err)
	}

	png1 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 1, 1, 1}
	png2 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 2, 2, 2, 2}
	png3 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 3, 3, 3, 3}
	p1 := filepath.Join(runDir1, "a.png")
	p2 := filepath.Join(runDir1, "b.png")
	p3 := filepath.Join(runDir2, "c.png")
	missingPath := filepath.Join(runDir2, "deleted.png")
	if err := os.WriteFile(p1, png1, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, png2, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p3, png3, 0o644); err != nil {
		t.Fatal(err)
	}

	ts := curNow.UTC().Format(time.RFC3339Nano)
	if err := srv.DB.InsertRun(&store.Run{
		ID: "run_exp_1", CreatedAt: ts, UpdatedAt: ts, Mode: "series",
		Title: "手冲咖啡指南", Status: "done", Dir: runDir1,
	}, []store.Image{
		{ID: "im_exp_1", RunID: "run_exp_1", Idx: 0, Status: "done", Path: p1, Theme: "第一页封面", CreatedAt: ts, UpdatedAt: ts},
		{ID: "im_exp_2", RunID: "run_exp_1", Idx: 1, Status: "done", Path: p2, Theme: "冲煮参数", CreatedAt: ts, UpdatedAt: ts},
		{ID: "im_exp_pend", RunID: "run_exp_1", Idx: 2, Status: "failed", Path: p2, Theme: "失败项", CreatedAt: ts, UpdatedAt: ts},
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.DB.InsertRun(&store.Run{
		ID: "run_exp_2", CreatedAt: ts, UpdatedAt: ts, Mode: "single",
		Title: "周末露营清单", Status: "done", Dir: runDir2,
	}, []store.Image{
		{ID: "im_exp_3", RunID: "run_exp_2", Idx: 0, Status: "done", Path: p3, Theme: "装备图鉴", CreatedAt: ts, UpdatedAt: ts},
		{ID: "im_exp_missing", RunID: "run_exp_2", Idx: 1, Status: "done", Path: missingPath, Theme: "已丢失", CreatedAt: ts, UpdatedAt: ts},
	}); err != nil {
		t.Fatal(err)
	}

	outDir := t.TempDir()
	dlDir := t.TempDir()
	prevDL := userDownloadsDirOverride
	userDownloadsDirOverride = dlDir
	t.Cleanup(func() { userDownloadsDirOverride = prevDL })

	host := &mockSaveHost{pickDir: filepath.Join(outDir, "picked")}
	srv.Host = host

	// (a) + (b) runIds expansion + items deduplication + skipped dedupe + pick_dir + groupByWork + reveal
	rrPick := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save-batch", map[string]any{
		"mode":        "pick_dir",
		"groupByWork": true,
		"reveal":      true,
		"items": []map[string]any{
			{"path": p1, "title": "第一页封面", "group": "手冲咖啡指南"},            // duplicates run_exp_1 im_exp_1
			{"imageId": "im_exp_missing", "path": missingPath, "title": "已丢失"}, // duplicates missing image in run_exp_2 (must count skipped only once)
			{"path": filepath.Join(worksDir, "does_not_exist.png"), "title": "不存在"},
		},
		"runIds": []string{"run_exp_1", "run_exp_2", "run_missing_id", "run_missing_id"},
	})
	if rrPick.Code != http.StatusOK {
		t.Fatalf("pick_dir batch failed: %d %s", rrPick.Code, rrPick.Body.String())
	}
	var pickResp struct {
		OK       bool     `json:"ok"`
		Saved    int      `json:"saved"`
		Count    int      `json:"count"`
		Skipped  int      `json:"skipped"`
		Dir      string   `json:"dir"`
		Paths    []string `json:"paths"`
		Revealed bool     `json:"revealed"`
	}
	if err := json.Unmarshal(rrPick.Body.Bytes(), &pickResp); err != nil {
		t.Fatal(err)
	}
	if !pickResp.OK || pickResp.Saved != 3 || pickResp.Count != 3 || pickResp.Skipped != 3 || !pickResp.Revealed {
		t.Fatalf("unexpected pick_dir resp: %+v", pickResp)
	}
	if len(host.openedPaths) != 1 || host.openedPaths[0] != host.pickDir {
		t.Fatalf("expected OpenPath(%q), got %+v", host.pickDir, host.openedPaths)
	}
	for _, wantRel := range []string{
		filepath.Join("手冲咖啡指南", "01_第一页封面.png"),
		filepath.Join("手冲咖啡指南", "02_冲煮参数.png"),
		filepath.Join("周末露营清单", "01_装备图鉴.png"),
	} {
		if _, err := os.Stat(filepath.Join(host.pickDir, wantRel)); err != nil {
			t.Fatalf("expected grouped file %s: %v", wantRel, err)
		}
	}

	// (c) downloads mode creates clean dated subfolder (and deduplicates on repeat)
	rrDL1 := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save-batch", map[string]any{
		"mode":   "downloads",
		"runIds": []string{"run_exp_1"},
		"reveal": true,
	})
	if rrDL1.Code != http.StatusOK {
		t.Fatalf("downloads batch 1 failed: %d %s", rrDL1.Code, rrDL1.Body.String())
	}
	var dlResp1 struct {
		Saved    int    `json:"saved"`
		Count    int    `json:"count"`
		Dir      string `json:"dir"`
		Revealed bool   `json:"revealed"`
	}
	_ = json.Unmarshal(rrDL1.Body.Bytes(), &dlResp1)
	wantDatedDir := filepath.Join(dlDir, "手绘风导出_20260420_103045")
	if dlResp1.Dir != wantDatedDir || dlResp1.Saved != 2 || dlResp1.Count != 2 || !dlResp1.Revealed {
		t.Fatalf("unexpected downloads resp 1: %+v (want dir=%s)", dlResp1, wantDatedDir)
	}
	if _, err := os.Stat(filepath.Join(wantDatedDir, "01_第一页封面.png")); err != nil {
		t.Fatalf("missing downloaded file 1: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wantDatedDir, "02_冲煮参数.png")); err != nil {
		t.Fatalf("missing downloaded file 2: %v", err)
	}

	rrDL2 := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save-batch", map[string]any{
		"mode":   "downloads",
		"runIds": []string{"run_exp_1"},
	})
	if rrDL2.Code != http.StatusOK {
		t.Fatalf("downloads batch 2 failed: %d %s", rrDL2.Code, rrDL2.Body.String())
	}
	var dlResp2 struct {
		Dir string `json:"dir"`
	}
	_ = json.Unmarshal(rrDL2.Body.Bytes(), &dlResp2)
	if dlResp2.Dir != filepath.Join(dlDir, "手绘风导出_20260420_103045 (2)") {
		t.Fatalf("expected deduplicated dated folder, got %q", dlResp2.Dir)
	}

	// (d) zip mode + GET /api/images/export-download (browser direct without X-Handraw-Token + invalid/expired 404)
	rrZip := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save-batch", map[string]any{
		"mode":        "zip",
		"subfolder":   "精选合集",
		"groupByWork": true,
		"reveal":      true,
		"runIds":      []string{"run_exp_1", "run_exp_2"},
	})
	if rrZip.Code != http.StatusOK {
		t.Fatalf("zip batch failed: %d %s", rrZip.Code, rrZip.Body.String())
	}
	var zipResp struct {
		OK          bool   `json:"ok"`
		Saved       int    `json:"saved"`
		Count       int    `json:"count"`
		Skipped     int    `json:"skipped"`
		Path        string `json:"path"`
		Dir         string `json:"dir"`
		FileName    string `json:"fileName"`
		DownloadURL string `json:"downloadUrl"`
		Revealed    bool   `json:"revealed"`
	}
	if err := json.Unmarshal(rrZip.Body.Bytes(), &zipResp); err != nil {
		t.Fatal(err)
	}
	if !zipResp.OK || zipResp.Saved != 3 || zipResp.Count != 3 || zipResp.Skipped != 1 || !zipResp.Revealed {
		t.Fatalf("unexpected zip resp: %+v", zipResp)
	}
	if !strings.HasPrefix(zipResp.DownloadURL, "/api/images/export-download?token=") {
		t.Fatalf("unexpected downloadUrl: %q", zipResp.DownloadURL)
	}
	if !strings.HasPrefix(zipResp.FileName, "精选合集_20260420_103045") || !strings.HasSuffix(zipResp.FileName, ".zip") {
		t.Fatalf("unexpected fileName: %q", zipResp.FileName)
	}
	if zipResp.Dir != filepath.Join(worksDir, "exports") {
		t.Fatalf("unexpected export dir: %q", zipResp.Dir)
	}

	// Browser direct <a href="/api/images/export-download?token=..."> WITHOUT X-Handraw-Token
	reqDirect := httptest.NewRequest(http.MethodGet, zipResp.DownloadURL, nil)
	reqDirect.Host = "127.0.0.1:18520"
	rrDirect := httptest.NewRecorder()
	h.ServeHTTP(rrDirect, reqDirect)
	if rrDirect.Code != http.StatusOK {
		t.Fatalf("direct export-download failed: %d %s", rrDirect.Code, rrDirect.Body.String())
	}
	if ct := rrDirect.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("expected Content-Type application/zip, got %q", ct)
	}
	if cd := rrDirect.Header().Get("Content-Disposition"); !strings.Contains(cd, `attachment; filename="export.zip"; filename*=UTF-8''`) {
		t.Fatalf("unexpected Content-Disposition: %q", cd)
	}
	zr, err := zip.NewReader(bytes.NewReader(rrDirect.Body.Bytes()), int64(rrDirect.Body.Len()))
	if err != nil {
		t.Fatalf("invalid streamed zip: %v", err)
	}
	gotEntries := map[string]bool{}
	for _, f := range zr.File {
		gotEntries[f.Name] = true
	}
	for _, want := range []string{
		"手冲咖啡指南/01_第一页封面.png",
		"手冲咖啡指南/02_冲煮参数.png",
		"周末露营清单/01_装备图鉴.png",
	} {
		if !gotEntries[want] {
			t.Fatalf("missing zip entry %q, got %+v", want, gotEntries)
		}
	}

	// Invalid token returns 404 (both with and without X-Handraw-Token)
	reqBad := httptest.NewRequest(http.MethodGet, "/api/images/export-download?token=nonexistent", nil)
	reqBad.Host = "127.0.0.1:18520"
	rrBad := httptest.NewRecorder()
	h.ServeHTTP(rrBad, reqBad)
	if rrBad.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for invalid token, got %d", rrBad.Code)
	}

	// Missing token without X-Handraw-Token returns 403
	reqNoTok := httptest.NewRequest(http.MethodGet, "/api/images/export-download", nil)
	reqNoTok.Host = "127.0.0.1:18520"
	rrNoTok := httptest.NewRecorder()
	h.ServeHTTP(rrNoTok, reqNoTok)
	if rrNoTok.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without token or auth, got %d", rrNoTok.Code)
	}

	// Expired token returns 404 after 15-min TTL
	curNow = curNow.Add(16 * time.Minute)
	reqExp := httptest.NewRequest(http.MethodGet, zipResp.DownloadURL, nil)
	reqExp.Host = "127.0.0.1:18520"
	rrExp := httptest.NewRecorder()
	h.ServeHTTP(rrExp, reqExp)
	if rrExp.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for expired token, got %d", rrExp.Code)
	}

	// (e) pick_dir_unsupported error code AND revealed=false when Host is nopHost{}
	srv.Host = nopHost{}
	rrUnsup := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save-batch", map[string]any{
		"mode":   "pick_dir",
		"runIds": []string{"run_exp_1"},
	})
	if rrUnsup.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when pick_dir unsupported, got %d %s", rrUnsup.Code, rrUnsup.Body.String())
	}
	var errResp struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rrUnsup.Body.Bytes(), &errResp)
	if errResp.Code != "pick_dir_unsupported" {
		t.Fatalf("expected code=pick_dir_unsupported, got %+v", errResp)
	}

	// nopHost.OpenPath returns error -> zip mode must report revealed=false so web triggers browser download
	rrWebZip := doReq(t, h, srv.Token, http.MethodPost, "/api/images/save-batch", map[string]any{
		"mode":   "zip",
		"reveal": true,
		"runIds": []string{"run_exp_1"},
	})
	if rrWebZip.Code != http.StatusOK {
		t.Fatalf("web zip batch failed: %d %s", rrWebZip.Code, rrWebZip.Body.String())
	}
	var webZipResp struct {
		Revealed    bool   `json:"revealed"`
		DownloadURL string `json:"downloadUrl"`
	}
	_ = json.Unmarshal(rrWebZip.Body.Bytes(), &webZipResp)
	if webZipResp.Revealed {
		t.Fatalf("expected revealed=false under nopHost, got true")
	}
	if !strings.HasPrefix(webZipResp.DownloadURL, "/api/images/export-download?token=") {
		t.Fatalf("expected valid downloadUrl under nopHost, got %q", webZipResp.DownloadURL)
	}

	// Defense-in-depth: token pointing outside WorksDir/exports or non-.zip file must return 404
	outsideZip := filepath.Join(t.TempDir(), "escape.zip")
	if err := os.WriteFile(outsideZip, []byte("PK\x03\x04fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	badTokOut := srv.registerExportDownload(outsideZip, "escape.zip")
	reqOut := httptest.NewRequest(http.MethodGet, "/api/images/export-download?token="+badTokOut, nil)
	reqOut.Host = "127.0.0.1:18520"
	rrOut := httptest.NewRecorder()
	h.ServeHTTP(rrOut, reqOut)
	if rrOut.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for token path outside WorksDir/exports, got %d", rrOut.Code)
	}

	nonZipInside := filepath.Join(worksDir, "exports", "secret.txt")
	if err := os.WriteFile(nonZipInside, []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	badTokExt := srv.registerExportDownload(nonZipInside, "secret.txt")
	reqExt := httptest.NewRequest(http.MethodGet, "/api/images/export-download?token="+badTokExt, nil)
	reqExt.Host = "127.0.0.1:18520"
	rrExt := httptest.NewRecorder()
	h.ServeHTTP(rrExt, reqExt)
	if rrExt.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for non-.zip token path, got %d", rrExt.Code)
	}

	// (f) Legacy POST /api/works/batch-export parity fields + working downloadUrl
	srv.Host = host
	rrLegacy := doReq(t, h, srv.Token, http.MethodPost, "/api/works/batch-export", map[string]any{
		"runIds": []string{"run_exp_1"},
		"reveal": true,
	})
	if rrLegacy.Code != http.StatusOK {
		t.Fatalf("legacy works batch-export failed: %d %s", rrLegacy.Code, rrLegacy.Body.String())
	}
	var legacyResp struct {
		OK          bool   `json:"ok"`
		Path        string `json:"path"`
		Dir         string `json:"dir"`
		FileName    string `json:"fileName"`
		DownloadURL string `json:"downloadUrl"`
		Count       int    `json:"count"`
		Revealed    bool   `json:"revealed"`
	}
	_ = json.Unmarshal(rrLegacy.Body.Bytes(), &legacyResp)
	if !legacyResp.OK || legacyResp.Count != 2 || legacyResp.Dir == "" || legacyResp.FileName == "" || !strings.HasPrefix(legacyResp.DownloadURL, "/api/images/export-download?token=") || !legacyResp.Revealed {
		t.Fatalf("unexpected legacy batch-export resp: %+v", legacyResp)
	}
	reqLegacyDL := httptest.NewRequest(http.MethodGet, legacyResp.DownloadURL, nil)
	reqLegacyDL.Host = "127.0.0.1:18520"
	rrLegacyDL := httptest.NewRecorder()
	h.ServeHTTP(rrLegacyDL, reqLegacyDL)
	if rrLegacyDL.Code != http.StatusOK || rrLegacyDL.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("legacy downloadUrl failed: %d ct=%q", rrLegacyDL.Code, rrLegacyDL.Header().Get("Content-Type"))
	}
}
