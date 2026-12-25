package jobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/store"
)

func TestSanitizeCustomFileName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"SKU-001", "SKU-001"},
		{"主图_正面.png", "主图_正面"},
		{"card.png.PNG", "card"},
		{"a/b\\c:d*e?f\"g<h>i|j", "a_b_c_d_e_f_g_h_i_j"},
		{"CON", "CON_img"},
		{"nul.png", "nul_img"},
		{"  ..hello world..  ", "hello_world"},
	}
	for _, tc := range cases {
		if got := SanitizeCustomFileName(tc.in); got != tc.want {
			t.Errorf("SanitizeCustomFileName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCustomFileNameCollisionAvoidance(t *testing.T) {
	dir := t.TempDir()
	specRaw, _ := json.Marshal(Spec{FileName: "主图_01.png"})
	run := store.Run{ID: "run_test1", Dir: dir, Meta: json.RawMessage(`{"sharedDir":true}`)}
	im := store.Image{ID: "img_1", RunID: run.ID, Idx: 0, Meta: specRaw}

	first := computeImageBaseName(run, im)
	if first != "主图_01" {
		t.Fatalf("first baseName = %q, want 主图_01", first)
	}
	if err := os.WriteFile(filepath.Join(dir, first+".png"), []byte("img1"), 0o644); err != nil {
		t.Fatal(err)
	}

	second := computeImageBaseName(run, im)
	if second != "主图_01_v2" {
		t.Fatalf("second baseName = %q, want 主图_01_v2", second)
	}
	if err := os.WriteFile(filepath.Join(dir, second+".png"), []byte("img2"), 0o644); err != nil {
		t.Fatal(err)
	}

	third := computeImageBaseName(run, im)
	if third != "主图_01_v3" {
		t.Fatalf("third baseName = %q, want 主图_01_v3", third)
	}
}
