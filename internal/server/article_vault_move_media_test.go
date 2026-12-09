package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArticleVaultMoveRewritesRelativeMediaAndPreventsBrokenImages(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	vault := t.TempDir()
	_ = doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vault})

	writeFile := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(vault, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	readFile := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(vault, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	pngStub := []byte("\x89PNG\r\n\x1a\nfake-png")
	mp4Stub := []byte("fake-mp4-video")
	writeFile("assets/cover.png", pngStub)
	writeFile("assets/my pic.png", pngStub)
	writeFile("media/demo.mp4", mp4Stub)
	writeFile("shared/logo.png", pngStub)
	writeFile("drafts/local/shot.png", pngStub)

	// 1. Move root article into nested directory posts/2026/intro.md.
	rootMD := strings.Join([]string{
		"---",
		"title: 测试文章",
		"cover: ./assets/cover.png",
		"---",
		"",
		"# 测试文章",
		"",
		"![封面](assets/cover.png)",
		"![带空格图](./assets/my%20pic.png \"示意图\")",
		"![角括号](<assets/my pic.png>)",
		`<video src="media/demo.mp4" controls></video>`,
		`<img src="./assets/cover.png" alt="html图">`,
		"![[./assets/cover.png|500]]",
		"![外链不变](https://example.com/a.png)",
		"```md",
		"![代码块不变](assets/cover.png)",
		"```",
	}, "\n")
	writeFile("intro.md", []byte(rootMD))

	rr := doReq(t, h, srv.Token, "POST", "/api/article/vault/rename", map[string]any{
		"from": "intro.md",
		"to":   "posts/2026/intro.md",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("move into nested dir failed: %d %s", rr.Code, rr.Body.String())
	}
	var moveRes struct {
		OK                bool     `json:"ok"`
		UpdatedMediaCount int      `json:"updatedMediaCount"`
		UpdatedFiles      []string `json:"updatedFiles"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &moveRes); err != nil {
		t.Fatal(err)
	}
	if !moveRes.OK || moveRes.UpdatedMediaCount < 7 {
		t.Fatalf("expected >=7 rewritten media links, got %+v", moveRes)
	}
	gotNested := readFile("posts/2026/intro.md")
	for _, want := range []string{
		"cover: ../../assets/cover.png",
		"![封面](../../assets/cover.png)",
		`![带空格图](../../assets/my%20pic.png "示意图")`,
		"![角括号](<../../assets/my pic.png>)",
		`<video src="../../media/demo.mp4" controls></video>`,
		`<img src="../../assets/cover.png" alt="html图">`,
		"![[../../assets/cover.png|500]]",
		"![外链不变](https://example.com/a.png)",
		"![代码块不变](assets/cover.png)",
	} {
		if !strings.Contains(gotNested, want) {
			t.Fatalf("moved nested note missing %q\nactual:\n%s", want, gotNested)
		}
	}
	// Verify /files/vault-asset serves every rewritten path from new note location with HTTP 200!
	for _, relHref := range []string{"../../assets/cover.png", "../../assets/my%20pic.png", "../../media/demo.mp4"} {
		u := "/files/vault-asset?path=" + url.QueryEscape(relHref) + "&from=" + url.QueryEscape("posts/2026/intro.md")
		rrServe := doReq(t, h, srv.Token, "GET", u, nil)
		if rrServe.Code != http.StatusOK {
			t.Fatalf("vault-asset failed for %s: %d", u, rrServe.Code)
		}
	}

	// 2. Move the article back from posts/2026/intro.md to root intro.md.
	rrBack := doReq(t, h, srv.Token, "POST", "/api/article/vault/rename", map[string]any{
		"from": "posts/2026/intro.md",
		"to":   "intro.md",
	})
	if rrBack.Code != http.StatusOK {
		t.Fatalf("move back to root failed: %d %s", rrBack.Code, rrBack.Body.String())
	}
	gotRoot := readFile("intro.md")
	if !strings.Contains(gotRoot, "![封面](assets/cover.png)") || !strings.Contains(gotRoot, `<video src="media/demo.mp4" controls></video>`) {
		t.Fatalf("moving back to root did not restore clean root-relative paths:\n%s", gotRoot)
	}

	// 3. Move an entire folder drafts/ (containing note + sibling local/shot.png + external ../shared/logo.png) to archive/drafts/.
	draftNote := "# 草稿\n\n![同目录图](local/shot.png)\n![外部共享图](../shared/logo.png)\n"
	writeFile("drafts/post.md", []byte(draftNote))
	writeFile("index.md", []byte("![引用草稿图](drafts/local/shot.png)\n"))

	rrDir := doReq(t, h, srv.Token, "POST", "/api/article/vault/rename", map[string]any{
		"from": "drafts",
		"to":   "archive/drafts",
	})
	if rrDir.Code != http.StatusOK {
		t.Fatalf("folder move failed: %d %s", rrDir.Code, rrDir.Body.String())
	}
	gotPost := readFile("archive/drafts/post.md")
	if !strings.Contains(gotPost, "![同目录图](local/shot.png)") {
		t.Fatalf("in-folder relative asset link should stay local/shot.png, got:\n%s", gotPost)
	}
	if !strings.Contains(gotPost, "![外部共享图](../../shared/logo.png)") {
		t.Fatalf("external shared asset link should update to ../../shared/logo.png, got:\n%s", gotPost)
	}
	gotIndex := readFile("index.md")
	if !strings.Contains(gotIndex, "![引用草稿图](archive/drafts/local/shot.png)") {
		t.Fatalf("external note referencing moved folder asset should update, got:\n%s", gotIndex)
	}

	// 4. Directly moving an image file updates notes referencing it.
	rrImg := doReq(t, h, srv.Token, "POST", "/api/article/vault/rename", map[string]any{
		"from": "shared/logo.png",
		"to":   "brand/logo.png",
	})
	if rrImg.Code != http.StatusOK {
		t.Fatalf("asset move failed: %d %s", rrImg.Code, rrImg.Body.String())
	}
	gotPostAfterImg := readFile("archive/drafts/post.md")
	if !strings.Contains(gotPostAfterImg, "![外部共享图](../../brand/logo.png)") {
		t.Fatalf("moving image asset should update referencing note, got:\n%s", gotPostAfterImg)
	}
}
