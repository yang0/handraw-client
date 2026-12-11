package server

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// #478: publishing a note inside a subdirectory (e.g. x-articles/小红书.md) that references
// vault-root images (assets/xhs-guide/01-jinru-shengtu.png), note-relative images, or Obsidian
// shortest-path images must resolve identically to preview (/files/vault-asset).
func TestResolvePublishMediaPathVaultSubdirAndRoot(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	vault := t.TempDir()
	rootImg := filepath.Join(vault, "assets", "xhs-guide", "01-jinru-shengtu.png")
	subImg := filepath.Join(vault, "x-articles", "local-pic.png")
	outsideImg := filepath.Join(filepath.Dir(vault), "outside-secret.png")
	_ = os.MkdirAll(filepath.Dir(rootImg), 0o755)
	_ = os.MkdirAll(filepath.Dir(subImg), 0o755)
	_ = os.WriteFile(rootImg, []byte("\x89PNG\r\n\x1a\nroot"), 0o644)
	_ = os.WriteFile(subImg, []byte("\x89PNG\r\n\x1a\nsub"), 0o644)
	_ = os.WriteFile(outsideImg, []byte("\x89PNG\r\n\x1a\nsecret"), 0o644)
	t.Cleanup(func() { _ = os.Remove(outsideImg) })

	rrRoot := doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vault})
	if rrRoot.Code != 200 {
		t.Fatalf("set vault root failed: %d %s", rrRoot.Code, rrRoot.Body.String())
	}

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "vault-asset with from subdir referencing vault-root assets",
			raw:  "/files/vault-asset?path=" + url.QueryEscape("assets/xhs-guide/01-jinru-shengtu.png") + "&from=" + url.QueryEscape("x-articles/小红书.md"),
			want: rootImg,
		},
		{
			name: "vault-asset with from subdir referencing note-local image",
			raw:  "/files/vault-asset?path=" + url.QueryEscape("local-pic.png") + "&from=" + url.QueryEscape("x-articles/小红书.md"),
			want: subImg,
		},
		{
			name: "legacy prepended subdir prefix on vault-root relative path",
			raw:  "x-articles/assets/xhs-guide/01-jinru-shengtu.png",
			want: rootImg,
		},
		{
			name: "obsidian shortest-path filename",
			raw:  "/files/vault-asset?path=" + url.QueryEscape("01-jinru-shengtu.png") + "&from=" + url.QueryEscape("x-articles/小红书.md"),
			want: rootImg,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := srv.resolvePublishMediaPath(tc.raw)
			if err != nil {
				t.Fatalf("resolvePublishMediaPath(%q) returned unexpected error: %v", tc.raw, err)
			}
			if filepath.Clean(got) != filepath.Clean(tc.want) {
				t.Fatalf("resolvePublishMediaPath(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	// Traversal outside vault must fail cleanly.
	if got, err := srv.resolvePublishMediaPath("/files/vault-asset?path=" + url.QueryEscape("../outside-secret.png") + "&from=" + url.QueryEscape("x-articles/小红书.md")); err == nil {
		t.Fatalf("expected error for traversal outside vault, got %q", got)
	}
}
