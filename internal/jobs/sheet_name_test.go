package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func TestSheetNameOriginalUpgrade(t *testing.T) {
	const name = "安妤"
	if !CanLabelSheet(name) {
		t.Skip("no local CJK font")
	}
	raw := makeTestPNG(t, 960, 540, color.RGBA{55, 55, 55, 255})
	expected, err := labelSheet(raw, name)
	if err != nil || bytes.Equal(expected, raw) {
		t.Fatalf("label: %v", err)
	}
	if got, err := labelSheet(raw, ""); err != nil || !bytes.Equal(raw, got) {
		t.Fatal("unrelated image changed")
	}
	other, err := labelSheet(raw, "安宁")
	if err != nil || bytes.Equal(other, expected) {
		t.Fatal("different names rendered identically")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(raw)
	}))
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("HANDRAW_SECRETS", "memory")
	t.Setenv("HANDRAW_HOME", dir)
	db, err := store.Open(filepath.Join(dir, "sheet.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mgr := New(db, site.NewWithBase(srv.URL, "test"), nil)
	meta, _ := json.Marshal(Spec{SheetName: name})
	im := store.Image{ID: "image", RunID: "sheet", Status: "running", Meta: meta}
	if err := db.InsertRun(&store.Run{ID: im.RunID, Dir: dir, Mode: "canvas", Status: "running"}, []store.Image{im}); err != nil {
		t.Fatal(err)
	}
	preview, err := labelSheet(makeTestPNG(t, 480, 270, color.RGBA{55, 55, 55, 255}), name)
	if err != nil {
		t.Fatal(err)
	}
	base, path, err := mgr.savePreview(im, preview, 0)
	if err != nil {
		t.Fatal(err)
	}
	mgr.upgradeOriginal(context.Background(), im, base, "/generated/sheet.png", path, name)
	got, err := db.GetImage(im.ID)
	if err != nil || got.Width != 960 || got.Path == path {
		t.Fatalf("original not saved: %v", err)
	}
	for file, want := range map[string][]byte{got.Path: expected, got.Thumb: preview} {
		actual, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(actual, want) {
			t.Fatalf("lost name in %s: %v", file, err)
		}
	}
}
