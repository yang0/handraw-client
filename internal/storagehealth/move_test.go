package storagehealth

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/store"
)

func TestStorageMigration(t *testing.T) {
	src := filepath.Join(t.TempDir(), "原目录 #100%")
	parent := t.TempDir()
	if e := os.MkdirAll(filepath.Join(src, "galleries"), 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(src, "db.sqlite")
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	external := t.TempDir()
	data, _ := json.Marshal(map[string]string{"worksDir": external, "path": filepath.Join(src, "galleries")})
	for name, b := range map[string][]byte{"settings.json": data, "galleries/image.png": []byte("picture")} {
		if e = os.WriteFile(filepath.Join(src, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = db.SetKV("wal", filepath.Join(src, "works")); e != nil {
		t.Fatal(e)
	}
	if st, e := os.Stat(path + "-wal"); e != nil || st.Size() == 0 {
		t.Fatal("missing WAL")
	}
	plan := Plan{src, parent}
	if e = validate(Plan{src, src}); e == nil {
		t.Fatal("nested target")
	}
	fail := errors.New("pin denied")
	if _, e = Migrate(plan, func(string) error { return fail }); !errors.Is(e, fail) {
		t.Fatal(e)
	}
	if items, _ := os.ReadDir(parent); len(items) != 0 {
		t.Fatal("partial target")
	}
	var pinned string
	dst, e := Migrate(plan, func(p string) error { pinned = p; return nil })
	if e != nil || dst != pinned {
		t.Fatal(e)
	}
	moved, e := store.Open(filepath.Join(dst, "db.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer moved.Close()
	for d, root := range map[*store.DB]string{db: src, moved: dst} {
		var got string
		if e = d.GetKV("wal", &got); e != nil || got != filepath.Join(root, "works") {
			t.Fatal(got, e)
		}
		b, _ := os.ReadFile(filepath.Join(root, "settings.json"))
		var cfg map[string]string
		if json.Unmarshal(b, &cfg) != nil || cfg["worksDir"] != external || cfg["path"] != filepath.Join(root, "galleries") {
			t.Fatal(string(b))
		}
		b, _ = os.ReadFile(filepath.Join(root, "galleries", "image.png"))
		if string(b) != "picture" {
			t.Fatal("missing picture")
		}
	}
}
func TestStorageDiagnostic(t *testing.T) {
	root := t.TempDir()
	works := filepath.Join(root, "private-account")
	if e := os.Mkdir(works, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(works, "生图工作台"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	report := Inspect(root, works, "vTest", nil)
	if !report.Failed || strings.Contains(report.Text, "private-account") || !strings.Contains(report.Text, "vTest") || report.Checks[len(report.Checks)-1].Status == "可写" {
		t.Fatal(report.Text)
	}
}
func TestStorageRejectBroken(t *testing.T) {
	p := Plan{t.TempDir(), t.TempDir()}
	for _, b := range []string{"", "corrupt"} {
		if b != "" {
			if e := os.WriteFile(filepath.Join(p.Source, "db.sqlite"), []byte(b), 0600); e != nil {
				t.Fatal(e)
			}
		}
		if _, e := Migrate(p, func(string) error { t.Fatal("published"); return nil }); e == nil {
			t.Fatal("accepted")
		}
	}
}

func TestRootMissing(t *testing.T) {
	existing := t.TempDir()
	if RootMissing(existing) {
		t.Fatalf("existing dir %q reported as missing", existing)
	}
	if !RootMissing("") {
		t.Fatal("empty path should be reported as missing")
	}
	absent := filepath.Join(existing, "does-not-exist")
	if !RootMissing(absent) {
		t.Fatalf("absent subdir %q should be reported as missing", absent)
	}
	if runtime.GOOS == "windows" {
		// Pick an unused drive letter (walk backwards from Z to M).
		for ch := 'Z'; ch >= 'M'; ch-- {
			vol := string(ch) + `:\`
			if _, err := os.Stat(vol); err != nil && !os.IsPermission(err) {
				if !RootMissing(filepath.Join(vol, appdir.AppName)) {
					t.Fatalf("missing drive root %q should be reported as missing", vol)
				}
				break
			}
		}
	}
}

func TestSwitchToDir(t *testing.T) {
	canon := func(p string) string {
		t.Helper()
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatalf("EvalSymlinks(%q): %v", p, err)
		}
		return filepath.Clean(resolved)
	}

	// 1. Plain parent -> creates <parent>\handraw-client
	parent := t.TempDir()
	var pinned string
	dst, err := SwitchToDir(parent, func(dir string) error {
		pinned = dir
		return nil
	})
	if err != nil {
		t.Fatalf("SwitchToDir plain parent failed: %v", err)
	}
	wantPlain := filepath.Join(canon(parent), appdir.AppName)
	if !strings.EqualFold(dst, wantPlain) || !strings.EqualFold(pinned, wantPlain) {
		t.Fatalf("expected %q, got dst=%q pinned=%q", wantPlain, dst, pinned)
	}

	// 2. Directory already named handraw-client -> no double nesting
	named := filepath.Join(t.TempDir(), appdir.AppName)
	if err := os.MkdirAll(named, 0o755); err != nil {
		t.Fatal(err)
	}
	dst, err = SwitchToDir(named, func(dir string) error {
		pinned = dir
		return nil
	})
	if err != nil {
		t.Fatalf("SwitchToDir named dir failed: %v", err)
	}
	wantNamed := canon(named)
	if !strings.EqualFold(dst, wantNamed) || !strings.EqualFold(pinned, wantNamed) {
		t.Fatalf("expected %q without nesting, got dst=%q pinned=%q", wantNamed, dst, pinned)
	}

	// 3. Directory already containing existing app data -> reused directly
	backup := filepath.Join(t.TempDir(), "my-backup")
	if err := os.MkdirAll(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "db.sqlite"), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst, err = SwitchToDir(backup, func(dir string) error {
		pinned = dir
		return nil
	})
	if err != nil {
		t.Fatalf("SwitchToDir existing backup failed: %v", err)
	}
	wantBackup := canon(backup)
	if !strings.EqualFold(dst, wantBackup) || !strings.EqualFold(pinned, wantBackup) {
		t.Fatalf("expected existing data dir %q reused directly, got dst=%q pinned=%q", wantBackup, dst, pinned)
	}

	// 4. Reject empty / relative / file targets
	filePath := filepath.Join(t.TempDir(), "not-a-dir.txt")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "relative/path", filePath} {
		if _, err := SwitchToDir(bad, func(string) error { t.Fatal("should not pin invalid target"); return nil }); err == nil {
			t.Fatalf("expected SwitchToDir(%q) to fail", bad)
		}
	}

	// 5. Pin error rolls back newly created empty handraw-client subfolder
	rollbackParent := t.TempDir()
	pinErr := errors.New("pin write failed")
	if _, err := SwitchToDir(rollbackParent, func(string) error { return pinErr }); !errors.Is(err, pinErr) {
		t.Fatalf("expected pin error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(rollbackParent, appdir.AppName)); !os.IsNotExist(err) {
		t.Fatal("expected newly created subfolder to be cleaned up when pin fails")
	}
}

func TestResetPointer(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only data-dir.txt pointer test")
	}
	fakeAppData := t.TempDir()
	t.Setenv("APPDATA", fakeAppData)
	t.Setenv("HANDRAW_HOME", "")

	ptrPath := filepath.Join(fakeAppData, appdir.AppName, "data-dir.txt")
	if err := os.MkdirAll(filepath.Dir(ptrPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ptrPath, []byte(`H:\handraw-client`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ResetPointer(); err != nil {
		t.Fatalf("ResetPointer failed: %v", err)
	}
	if _, err := os.Stat(ptrPath); !os.IsNotExist(err) {
		t.Fatalf("expected pointer file removed, stat err=%v", err)
	}
	// Second call when file is already gone must still succeed.
	if err := ResetPointer(); err != nil {
		t.Fatalf("ResetPointer idempotent call failed: %v", err)
	}
}
