package galleries

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCandidateSourceURLsOrder(t *testing.T) {
	src := MarketGallerySource{
		Type: "json",
		URL:  "https://raw.githubusercontent.com/yang0/handraw-galleries/main/galleries/demo.json",
		Mirrors: map[string]string{
			RuiCMirrorGitHub:  "https://raw.githubusercontent.com/yang0/handraw-galleries/main/galleries/demo.json",
			RuiCMirrorGitee:   "https://gitee.com/yang02010/handraw-galleries/raw/main/galleries/demo.json",
			RuiCMirrorAtomGit: "https://api.atomgit.com/api/v5/repos/yang0/handraw-galleries/raw/galleries/demo.json?ref=main",
		},
	}

	gotDefault := candidateSourceURLs(src, "")
	wantDefault := []string{
		src.Mirrors[RuiCMirrorAtomGit],
		src.Mirrors[RuiCMirrorGitee],
		src.Mirrors[RuiCMirrorGitHub],
	}
	if !reflect.DeepEqual(gotDefault, wantDefault) {
		t.Fatalf("default order mismatch:\n got: %v\nwant: %v", gotDefault, wantDefault)
	}

	// Missing atomgit must still try gitee before falling back to GitHub / src.URL.
	noAtomGit := MarketGallerySource{
		Type: "json",
		URL:  "https://raw.githubusercontent.com/yang0/handraw-galleries/main/galleries/demo.json",
		Mirrors: map[string]string{
			RuiCMirrorGitee:  "https://gitee.com/yang02010/handraw-galleries/raw/main/galleries/demo.json",
			RuiCMirrorGitHub: "https://raw.githubusercontent.com/yang0/handraw-galleries/main/galleries/demo.json",
		},
	}
	gotNoAG := candidateSourceURLs(noAtomGit, RuiCMirrorAtomGit)
	wantNoAG := []string{
		noAtomGit.Mirrors[RuiCMirrorGitee],
		noAtomGit.Mirrors[RuiCMirrorGitHub],
	}
	if !reflect.DeepEqual(gotNoAG, wantNoAG) {
		t.Fatalf("missing-atomgit order mismatch:\n got: %v\nwant: %v", gotNoAG, wantNoAG)
	}

	// Explicit preferred mirror comes first, followed by atomgit -> gitee -> github -> src.URL.
	srcWithDistinctURL := MarketGallerySource{
		Type: "json",
		URL:  "https://example.com/fallback.json",
		Mirrors: map[string]string{
			RuiCMirrorAtomGit: "https://atomgit.example/demo.json",
			RuiCMirrorGitee:   "https://gitee.example/demo.json",
			RuiCMirrorGitHub:  "https://github.example/demo.json",
			"custom":          "https://custom.example/demo.json",
		},
	}
	gotGH := candidateSourceURLs(srcWithDistinctURL, RuiCMirrorGitHub)
	wantGH := []string{
		"https://github.example/demo.json",
		"https://atomgit.example/demo.json",
		"https://gitee.example/demo.json",
		"https://custom.example/demo.json",
		"https://example.com/fallback.json",
	}
	if !reflect.DeepEqual(gotGH, wantGH) {
		t.Fatalf("github-preferred order mismatch:\n got: %v\nwant: %v", gotGH, wantGH)
	}
}

func TestBuiltinFallbackGalleriesCompletenessAndAtomGit(t *testing.T) {
	fb := BuiltinFallbackGalleries()
	byID := map[string]MarketGallery{}
	for _, g := range fb {
		byID[g.ID] = g
	}
	wantIDs := []string{
		"ruic-poses",
		"ruic-costumes",
		"ruic-faces",
		"hanfu-poses",
		"hanfu-costumes",
		"hanfu-heads",
		"pose-lineart",
	}
	for _, id := range wantIDs {
		g, ok := byID[id]
		if !ok {
			t.Fatalf("missing fallback gallery %q", id)
		}
		ag := g.Source.Mirrors[RuiCMirrorAtomGit]
		if !strings.HasPrefix(ag, "https://api.atomgit.com/api/v5/repos/yang0/") || !strings.HasSuffix(ag, "?ref=main") {
			t.Fatalf("gallery %q has invalid atomgit mirror URL: %q", id, ag)
		}
		cands := candidateSourceURLs(g.Source, RuiCMirrorAtomGit)
		if len(cands) == 0 || cands[0] != ag {
			t.Fatalf("gallery %q default candidate[0] = %v, want atomgit %q", id, cands, ag)
		}
	}
}

func TestListExternalPacksDefaultsToAtomGitAndMirrorOrder(t *testing.T) {
	dir := t.TempDir()
	// Installed manifest without explicit mirror should report AtomGit as default.
	if err := os.WriteFile(filepath.Join(dir, "ruic-poses.json"), []byte(`{"id":"ruic-poses","name":"Poses","items":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Installed manifest with explicit gitee mirror should keep gitee.
	if err := os.WriteFile(filepath.Join(dir, "ruic-faces.json"), []byte(`{"id":"ruic-faces","name":"Faces","mirror":"gitee","items":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	packs := ListExternalPacks(dir)
	got := map[string]string{}
	for _, p := range packs {
		got[p.ID] = p.Mirror
	}
	if got["ruic-poses"] != RuiCMirrorAtomGit {
		t.Fatalf("expected default mirror %q for ruic-poses, got %q", RuiCMirrorAtomGit, got["ruic-poses"])
	}
	if got["ruic-faces"] != RuiCMirrorGitee {
		t.Fatalf("expected explicit mirror %q preserved for ruic-faces, got %q", RuiCMirrorGitee, got["ruic-faces"])
	}

	if !reflect.DeepEqual(mirrorOrder(""), []string{RuiCMirrorAtomGit, RuiCMirrorGitee, RuiCMirrorGitHub}) {
		t.Fatalf("unexpected default mirrorOrder: %v", mirrorOrder(""))
	}
	if !reflect.DeepEqual(mirrorOrder(RuiCMirrorGitee), []string{RuiCMirrorGitee, RuiCMirrorAtomGit, RuiCMirrorGitHub}) {
		t.Fatalf("unexpected gitee mirrorOrder: %v", mirrorOrder(RuiCMirrorGitee))
	}
	if !reflect.DeepEqual(mirrorOrder(RuiCMirrorGitHub), []string{RuiCMirrorGitHub, RuiCMirrorAtomGit, RuiCMirrorGitee}) {
		t.Fatalf("unexpected github mirrorOrder: %v", mirrorOrder(RuiCMirrorGitHub))
	}
}
