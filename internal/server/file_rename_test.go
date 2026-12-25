package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func TestRenameLocalFileSyncsDiskThumbAndDB(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	worksDir := settings.Get().WorksDir
	runDir := filepath.Join(worksDir, "工作流", "rename_case")
	thumbsDir := filepath.Join(runDir, ".thumbs")
	if err := os.MkdirAll(thumbsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldImg := filepath.Join(runDir, "091205_old_abc_01.png")
	oldThumb := filepath.Join(thumbsDir, "091205_old_abc_01.jpg")
	if err := os.WriteFile(oldImg, []byte("pngdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldThumb, []byte("jpgdata"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := &store.Run{
		ID:     "run_ren_1",
		Mode:   "canvas",
		Title:  "重命名测试",
		Status: "done",
		Dir:    runDir,
		Meta:   json.RawMessage(`{"sharedDir":true}`),
	}
	imgs := []store.Image{{
		ID:     "img_ren_1",
		RunID:  run.ID,
		Idx:    0,
		Status: "done",
		Path:   oldImg,
		Thumb:  oldThumb,
		Theme:  "测试主题",
	}}
	if err := srv.DB.InsertRun(run, imgs); err != nil {
		t.Fatal(err)
	}

	// 1. Happy path rename (strips duplicate .png automatically)
	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/files/rename", map[string]any{
		"path":    oldImg,
		"newName": "主图_正面.png",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("rename HTTP %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK           bool   `json:"ok"`
		NewPath      string `json:"newPath"`
		NewThumbPath string `json:"newThumbPath"`
		FileName     string `json:"fileName"`
		BaseName     string `json:"baseName"`
		UpdatedRuns  int    `json:"updatedRuns"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	wantImg := filepath.Join(runDir, "主图_正面.png")
	wantThumb := filepath.Join(thumbsDir, "主图_正面.jpg")
	if !resp.OK || resp.FileName != "主图_正面.png" || resp.BaseName != "主图_正面" || !strings.EqualFold(resp.NewPath, wantImg) {
		t.Fatalf("unexpected rename response: %+v", resp)
	}
	if resp.UpdatedRuns != 1 {
		t.Fatalf("expected updatedRuns=1, got %d", resp.UpdatedRuns)
	}
	if _, err := os.Stat(wantImg); err != nil {
		t.Fatalf("expected renamed image on disk: %v", err)
	}
	if _, err := os.Stat(oldImg); !os.IsNotExist(err) {
		t.Fatalf("expected old image removed, stat err=%v", err)
	}
	if _, err := os.Stat(wantThumb); err != nil {
		t.Fatalf("expected synced thumb on disk: %v", err)
	}
	dbImg, err := srv.DB.GetImage("img_ren_1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(dbImg.Path, wantImg) || !strings.EqualFold(dbImg.Thumb, wantThumb) {
		t.Fatalf("DB image not updated: path=%q thumb=%q", dbImg.Path, dbImg.Thumb)
	}

	// 2. Conflict when target already exists
	otherImg := filepath.Join(runDir, "existing.png")
	if err := os.WriteFile(otherImg, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	rrConflict := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/files/rename", map[string]any{
		"path":    wantImg,
		"newName": "existing",
	})
	if rrConflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 conflict, got %d: %s", rrConflict.Code, rrConflict.Body.String())
	}

	// 3. Reject path traversal in newName and forbidden outside path
	rrTrav := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/files/rename", map[string]any{
		"path":    wantImg,
		"newName": "../escape",
	})
	if rrTrav.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on path traversal, got %d", rrTrav.Code)
	}
	outsideFile := filepath.Join(t.TempDir(), "outside.png")
	_ = os.WriteFile(outsideFile, []byte("x"), 0o644)
	rrForbid := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/files/rename", map[string]any{
		"path":    outsideFile,
		"newName": "hacked",
	})
	if rrForbid.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outside path, got %d: %s", rrForbid.Code, rrForbid.Body.String())
	}
}

func TestCanvasSheetExportPrefersCleanCustomFileName(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	srcDir := t.TempDir()
	// Simulate a redrawn source file that had _v2 on disk
	src1 := filepath.Join(srcDir, "SKU-001_v2.png")
	src2 := filepath.Join(srcDir, "raw_2.png")
	if err := os.WriteFile(src1, []byte("png1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src2, []byte("png2"), 0o644); err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/sheet/export", map[string]any{
		"title":        "自定义命名导出",
		"groupSubdirs": false,
		"nameTemplate": "{index}_{group}_{title}",
		"rows": []map[string]any{
			{
				"rowId":     "r1",
				"rowIndex":  1,
				"group":     "第一组",
				"fileName":  "SKU-001",
				"title":     "长标题截断测试",
				"prompt":    "商品正面展示",
				"imagePath": src1,
			},
			{
				"rowId":     "r2",
				"rowIndex":  2,
				"group":     "第一组",
				"fileName":  "",
				"title":     "未命名回退",
				"prompt":    "商品细节展示",
				"imagePath": src2,
			},
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("export HTTP %d: %s", rr.Code, rr.Body.String())
	}
	var out struct {
		OK       bool   `json:"ok"`
		Dir      string `json:"dir"`
		Exported int    `json:"exported"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Exported != 2 {
		t.Fatalf("unexpected export output: %+v", out)
	}
	// Row 1 has custom fileName -> clean SKU-001.png (no _v2 suffix!)
	if _, err := os.Stat(filepath.Join(out.Dir, "SKU-001.png")); err != nil {
		t.Fatalf("expected clean custom filename SKU-001.png in export dir: %v", err)
	}
	// Row 2 has no custom fileName -> falls back to {index}_{group}_{title}
	if _, err := os.Stat(filepath.Join(out.Dir, "002_第一组_未命名回退.png")); err != nil {
		t.Fatalf("expected fallback filename 002_第一组_未命名回退.png in export dir: %v", err)
	}
}
