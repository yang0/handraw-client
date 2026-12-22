package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
)

func TestCustomStylePromotesExternalCover(t *testing.T) {
	root := t.TempDir()
	appdir.SetRoot(root)
	t.Cleanup(func() { appdir.SetRoot("") })
	source := filepath.Join(t.TempDir(), "completed-work", "cover.png")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, png, 0o644); err != nil {
		t.Fatal(err)
	}
	s, _ := setupTestServer(t, "http://127.0.0.1:1")
	res := doReq(t, s.Handler(), s.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"name": "外部作品封面持久化", "description": "暖纸水彩晕染和克制朱红", "image": source,
	})
	if res.Code != http.StatusOK {
		t.Fatalf("put style: %d %s", res.Code, res.Body.String())
	}
	var out struct {
		Style struct {
			Image string `json:"image"`
		} `json:"style"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Style.Image == "" || out.Style.Image == source || !strings.Contains(filepath.ToSlash(out.Style.Image), "/library/uploads/") {
		t.Fatalf("cover was not promoted: %q", out.Style.Image)
	}
	if _, err := os.Stat(out.Style.Image); err != nil {
		t.Fatalf("promoted cover missing: %v", err)
	}
}
