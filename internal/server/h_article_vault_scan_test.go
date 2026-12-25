package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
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
	// Later alphabetical folder with direct + nested Markdown notes.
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

	// Simulate asset cap hit (maxAssets=10 < 40 images), while maxNotes=100 is generous.
	tree, totalCount, truncated := scanVaultTreeWithLimits(root, 12, 100, 10)
	if !truncated {
		t.Fatalf("expected truncated=true when assets exceed maxAssets")
	}
	// 4 md notes + 10 capped images = 14 total entries.
	if totalCount != 14 {
		t.Fatalf("expected totalCount=14 (4 notes + 10 assets), got %d", totalCount)
	}
	mdPaths := collectVaultPaths(tree, "file")
	for _, rel := range expectedNotes {
		if !mdPaths[rel] {
			t.Fatalf("missing markdown note %q after asset cap saturation; got %v", rel, mdPaths)
		}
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

func TestArticleVaultTreeNotesOnly(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	root := t.TempDir()
	// Nested directories with notes + non-md assets
	if err := os.MkdirAll(filepath.Join(root, "2026", "12", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "zeta-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Image-only / asset-only directories (including nested) and completely empty directory
	if err := os.MkdirAll(filepath.Join(root, "images-only", "nested-assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "empty-dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	notes := []string{
		"2026/12/a.markdown",
		"2026/12/sub/deep.md",
		"zeta-dir/note.md",
		"Beta.md",
		"alpha.md",
	}
	for _, rel := range notes {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.WriteFile(abs, []byte("# "+rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Heavy non-md assets
	for i := 0; i < 30; i++ {
		if err := os.WriteFile(filepath.Join(root, "images-only", fmt.Sprintf("pic_%02d.png", i)), []byte("png"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "images-only", "nested-assets", "spec.pdf"), []byte("pdf"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "2026", "12", "cover.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "2026", "12", "meta.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = root
		return nil
	}); err != nil {
		t.Fatalf("settings.Update: %v", err)
	}

	// 1. notesOnly=1 returns only Markdown notes, prunes empty/image-only dirs, never trips truncated for assets, sorts dirs before files
	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/article/vault/tree?notesOnly=1", nil)
	if rr.Code != 200 {
		t.Fatalf("GET /api/article/vault/tree?notesOnly=1 failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Dir       string         `json:"dir"`
		Name      string         `json:"name"`
		Exists    bool           `json:"exists"`
		Tree      []vaultNode    `json:"tree"`
		FileCount int            `json:"fileCount"`
		NoteCount int            `json:"noteCount"`
		Truncated bool           `json:"truncated"`
		Vaults    []vaultSummary `json:"vaults"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.Exists || resp.Truncated {
		t.Fatalf("expected exists=true truncated=false, got exists=%v truncated=%v", resp.Exists, resp.Truncated)
	}
	if resp.NoteCount != 5 || resp.FileCount != 5 {
		t.Fatalf("expected noteCount=5 fileCount=5, got noteCount=%d fileCount=%d", resp.NoteCount, resp.FileCount)
	}
	// Top-level order: dirs first ("2026", "zeta-dir"), then files ("alpha.md", "Beta.md")
	wantTop := []struct {
		name string
		kind string
	}{
		{"2026", "dir"},
		{"zeta-dir", "dir"},
		{"alpha.md", "file"},
		{"Beta.md", "file"},
	}
	if len(resp.Tree) != len(wantTop) {
		t.Fatalf("expected %d top-level nodes (pruned images-only & empty-dir), got %d: %+v", len(wantTop), len(resp.Tree), resp.Tree)
	}
	for i, w := range wantTop {
		if resp.Tree[i].Name != w.name || resp.Tree[i].Kind != w.kind {
			t.Fatalf("top[%d] = (%q,%q), want (%q,%q)", i, resp.Tree[i].Name, resp.Tree[i].Kind, w.name, w.kind)
		}
	}
	// Verify every node in tree is either dir or markdown file, and all 5 notes are present
	var checkNodes func(nodes []vaultNode)
	checkNodes = func(nodes []vaultNode) {
		for _, nd := range nodes {
			if nd.Kind == "dir" {
				if len(nd.Children) == 0 {
					t.Fatalf("found unpruned empty dir %q in notesOnly tree", nd.Path)
				}
				checkNodes(nd.Children)
			} else if nd.Kind != "file" {
				t.Fatalf("unexpected non-markdown node in notesOnly tree: %+v", nd)
			}
		}
	}
	checkNodes(resp.Tree)
	gotPaths := collectVaultPaths(resp.Tree, "file")
	for _, rel := range notes {
		if !gotPaths[rel] {
			t.Fatalf("missing note %q in notesOnly tree; got %v", rel, gotPaths)
		}
	}

	// 2. notesOnly=true alias works identically
	rrTrue := doReq(t, h, srv.Token, http.MethodGet, "/api/article/vault/tree?notesOnly=true", nil)
	if rrTrue.Code != 200 {
		t.Fatalf("GET notesOnly=true failed: %d", rrTrue.Code)
	}
	var respTrue struct {
		FileCount int  `json:"fileCount"`
		NoteCount int  `json:"noteCount"`
		Truncated bool `json:"truncated"`
	}
	_ = json.Unmarshal(rrTrue.Body.Bytes(), &respTrue)
	if respTrue.FileCount != 5 || respTrue.NoteCount != 5 || respTrue.Truncated {
		t.Fatalf("unexpected notesOnly=true payload: %+v", respTrue)
	}

	// 3. Default endpoint (without notesOnly) remains unchanged: includes images, assets, and empty-dir
	rrDef := doReq(t, h, srv.Token, http.MethodGet, "/api/article/vault/tree", nil)
	if rrDef.Code != 200 {
		t.Fatalf("GET default vault tree failed: %d", rrDef.Code)
	}
	var respDef struct {
		Tree      []vaultNode `json:"tree"`
		FileCount int         `json:"fileCount"`
		NoteCount int         `json:"noteCount"`
	}
	_ = json.Unmarshal(rrDef.Body.Bytes(), &respDef)
	if respDef.NoteCount != 5 || respDef.FileCount <= 5 {
		t.Fatalf("expected default tree to include non-md assets (fileCount > 5), got noteCount=%d fileCount=%d", respDef.NoteCount, respDef.FileCount)
	}
	hasEmptyDir := false
	for _, nd := range respDef.Tree {
		if nd.Kind == "dir" && nd.Name == "empty-dir" {
			hasEmptyDir = true
		}
	}
	if !hasEmptyDir {
		t.Fatalf("expected default vault tree to preserve empty-dir")
	}

	// 4. Direct helper check: maxNotes truncation only triggers when notes exceed maxNotes, not assets
	_, cnt, trunc := scanVaultNotesTreeOpts(root, 12, 3, false)
	if !trunc || cnt != 3 {
		t.Fatalf("expected truncated=true count=3 when maxNotes=3, got truncated=%v count=%d", trunc, cnt)
	}
}
