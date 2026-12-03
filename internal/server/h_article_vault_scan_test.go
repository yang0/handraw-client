package server

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func collectVaultPaths(nodes []vaultNode, kind string) map[string]bool {
	out := map[string]bool{}
	var visit func(list []vaultNode)
	visit = func(list []vaultNode) {
		for _, nd := range list {
			if nd.Kind == "dir" {
				visit(nd.Children)
				continue
			}
			if kind == "" || nd.Kind == kind {
				out[nd.Path] = true
			}
		}
	}
	visit(nodes)
	return out
}

func TestScanVaultTree_HeavyMediaDoesNotStarveMarkdownNotes(t *testing.T) {
	root := t.TempDir()
	// Earlier alphabetical folder packed with images that saturate maxAssets.
	imgDir := filepath.Join(root, "2026-11", "images")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		p := filepath.Join(imgDir, fmt.Sprintf("img_%03d.png", i))
		if err := os.WriteFile(p, []byte("png"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Later alphabetical folder with direct + nested Markdown notes and a canvas.
	nowDir := filepath.Join(root, "now")
	nowSub := filepath.Join(nowDir, "2026-10-18", "02_tools")
	if err := os.MkdirAll(nowSub, 0o755); err != nil {
		t.Fatal(err)
	}
	expectedNotes := []string{
		"now/a-note.md",
		"now/z-note.md",
		"now/2026-10-18/02_tools/tool-01.md",
		"readme.md",
	}
	for _, rel := range expectedNotes {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.WriteFile(abs, []byte("# "+rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(nowDir, "board.canvas"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Simulate asset cap hit (maxAssets=10 < 40 images), while maxNotes=100 is generous.
	tree, totalCount, truncated := scanVaultTreeWithLimits(root, 12, 100, 10)
	if !truncated {
		t.Fatalf("expected truncated=true when assets exceed maxAssets")
	}
	// 5 notes (4 md + 1 canvas) + 10 capped images = 15 total entries.
	if totalCount != 15 {
		t.Fatalf("expected totalCount=15 (5 notes + 10 assets), got %d", totalCount)
	}
	mdPaths := collectVaultPaths(tree, "file")
	for _, rel := range expectedNotes {
		if !mdPaths[rel] {
			t.Fatalf("missing markdown note %q after asset cap saturation; got %v", rel, mdPaths)
		}
	}
	canvasPaths := collectVaultPaths(tree, "canvas")
	if !canvasPaths["now/board.canvas"] {
		t.Fatalf("missing canvas file now/board.canvas; got %v", canvasPaths)
	}
	if !dirHasMarkdown(root) {
		t.Fatalf("expected dirHasMarkdown(root)=true")
	}
}

func TestBuildVaultLinkIndex_HeavyAttachmentsDoNotStarveNotes(t *testing.T) {
	root := t.TempDir()
	imgDir := filepath.Join(root, "2026-11")
	nowDir := filepath.Join(root, "now")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nowDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if err := os.WriteFile(filepath.Join(imgDir, fmt.Sprintf("pic_%02d.jpg", i)), []byte("jpg"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(nowDir, "alpha.md"), []byte("# Alpha\nSee [[beta]]"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nowDir, "beta.md"), []byte("# Beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	idx := buildVaultLinkIndexWithLimits(root, 12, 100, 5)
	if len(idx.Attachments) != 5 {
		t.Fatalf("expected capped 5 attachments, got %d", len(idx.Attachments))
	}
	if len(idx.Notes) != 2 {
		t.Fatalf("expected all 2 notes in now/, got %d (%v)", len(idx.Notes), idx.Notes)
	}
	if _, ok := idx.NoteByPath["now/alpha.md"]; !ok {
		t.Fatalf("missing now/alpha.md in link index")
	}
	if _, ok := idx.NoteByPath["now/beta.md"]; !ok {
		t.Fatalf("missing now/beta.md in link index")
	}
}
