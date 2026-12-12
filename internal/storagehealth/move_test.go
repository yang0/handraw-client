package storagehealth

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
