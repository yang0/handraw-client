package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

type mockSaveHost struct {
	saveTarget string
	pickDir    string
	saveCalled bool
	lastName   string
}

func (m *mockSaveHost) OpenURL(string) error                   { return nil }
func (m *mockSaveHost) OpenPath(string) error                  { return nil }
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
