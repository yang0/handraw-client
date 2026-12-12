package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArticleVaultTreeReadWriteEmbedAndSecurity(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	vault := t.TempDir()
	_ = os.MkdirAll(filepath.Join(vault, "2026", "随笔"), 0o755)
	_ = os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o755)
	_ = os.MkdirAll(filepath.Join(vault, "empty_assets"), 0o755)
	_ = os.MkdirAll(filepath.Join(vault, "unsupported_only"), 0o755)
	_ = os.WriteFile(filepath.Join(vault, ".obsidian", "config.md"), []byte("hidden"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "empty_assets", "pic.png"), []byte("not-md"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "unsupported_only", "archive.zip"), []byte("PK\x03\x04"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "README.md"), []byte("# 欢迎来到手绘文章库\n\n第一段正文。"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "2026", "随笔", "咖啡日记.md"), []byte("# 秋日咖啡日记\n\n清晨手冲一杯浅烘豆。"), 0o644)

	// 1. Set vault root & verify tree structure (includes supported assets like .png; prunes .obsidian and unsupported-only folders).
	rrRoot := doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vault})
	if rrRoot.Code != 200 {
		t.Fatalf("set root failed: %d %s", rrRoot.Code, rrRoot.Body.String())
	}
	var rootRes struct {
		Dir       string      `json:"dir"`
		FileCount int         `json:"fileCount"`
		NoteCount int         `json:"noteCount"`
		Tree      []vaultNode `json:"tree"`
	}
	_ = json.Unmarshal(rrRoot.Body.Bytes(), &rootRes)
	if rootRes.FileCount != 3 || rootRes.NoteCount != 2 || len(rootRes.Tree) != 3 {
		t.Fatalf("expected 3 files (2 md + 1 png) and 3 top nodes (2026, empty_assets, README.md), got fileCount=%d noteCount=%d tree=%+v", rootRes.FileCount, rootRes.NoteCount, rootRes.Tree)
	}
	if rootRes.Tree[0].Kind != "dir" || rootRes.Tree[0].Name != "2026" || rootRes.Tree[1].Name != "empty_assets" || rootRes.Tree[2].Name != "README.md" {
		t.Fatalf("expected dirs sorted before files, got %+v", rootRes.Tree)
	}
	if len(rootRes.Tree[1].Children) != 1 || rootRes.Tree[1].Children[0].Kind != "image" || rootRes.Tree[1].Children[0].Ext != "png" {
		t.Fatalf("expected empty_assets/pic.png classified as image, got %+v", rootRes.Tree[1].Children)
	}

	// 2. Read nested markdown file.
	rrRead := doReq(t, h, srv.Token, "GET", "/api/article/vault/file?path=2026/%E9%9A%8F%E7%AC%94/%E5%92%96%E5%95%A1%E6%97%A5%E8%AE%B0.md", nil)
	if rrRead.Code != 200 {
		t.Fatalf("read file failed: %d %s", rrRead.Code, rrRead.Body.String())
	}
	var readRes struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	_ = json.Unmarshal(rrRead.Body.Bytes(), &readRes)
	if readRes.Title != "秋日咖啡日记" || !strings.Contains(readRes.Content, "清晨手冲") {
		t.Fatalf("unexpected file read: %+v", readRes)
	}

	// 3. Reject path traversal & non-markdown extensions.
	rrEsc := doReq(t, h, srv.Token, "GET", "/api/article/vault/file?path=../secret.md", nil)
	if rrEsc.Code != 400 {
		t.Fatalf("expected 400 for path traversal, got %d", rrEsc.Code)
	}
	rrNonMD := doReq(t, h, srv.Token, "GET", "/api/article/vault/file?path=empty_assets/pic.png", nil)
	if rrNonMD.Code != 400 {
		t.Fatalf("expected 400 for non-md file, got %d", rrNonMD.Code)
	}

	// 4. Write & embed generated image into markdown file as relative assets link + persist sidecar meta.
	imgPath := filepath.Join(t.TempDir(), "gen.png")
	_ = os.WriteFile(imgPath, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00}, 0o644)
	rrWrite := doReq(t, h, srv.Token, "PUT", "/api/article/vault/file", map[string]any{
		"path":        "2026/随笔/咖啡日记.md",
		"title":       "秋日咖啡日记",
		"content":     "# 秋日咖啡日记\n\n清晨手冲一杯浅烘豆。",
		"meta":        map[string]any{"style": "FA-013"},
		"embedImages": true,
		"slots": []map[string]any{
			{"role": "inline", "anchor": "清晨手冲一杯浅烘豆", "title": "手冲插图", "imagePath": imgPath},
		},
	})
	if rrWrite.Code != 200 {
		t.Fatalf("write embed failed: %d %s", rrWrite.Code, rrWrite.Body.String())
	}
	var writeRes struct {
		Content       string `json:"content"`
		WrittenImages int    `json:"writtenImages"`
	}
	_ = json.Unmarshal(rrWrite.Body.Bytes(), &writeRes)
	if writeRes.WrittenImages != 1 || !strings.Contains(writeRes.Content, "![手冲插图](assets/咖啡日记/01.png)") {
		t.Fatalf("expected embedded relative image link, got %+v", writeRes)
	}
	if _, err := os.Stat(filepath.Join(vault, "2026", "随笔", "assets", "咖啡日记", "01.png")); err != nil {
		t.Fatalf("expected copied asset next to md file: %v", err)
	}

	// 5. Re-read confirms sidecar meta persisted in SQLite without polluting vault.
	rrRead2 := doReq(t, h, srv.Token, "GET", "/api/article/vault/file?path=2026/%E9%9A%8F%E7%AC%94/%E5%92%96%E5%95%A1%E6%97%A5%E8%AE%B0.md", nil)
	if !strings.Contains(rrRead2.Body.String(), `"FA-013"`) {
		t.Fatalf("expected sidecar meta FA-013 returned, got %s", rrRead2.Body.String())
	}

	// 6. Create & delete a new markdown file.
	rrCreate := doReq(t, h, srv.Token, "PUT", "/api/article/vault/file", map[string]any{
		"path":    "2026/新建笔记",
		"content": "# 新建笔记\n\n测试内容",
	})
	if rrCreate.Code != 200 || !strings.Contains(rrCreate.Body.String(), "2026/新建笔记.md") {
		t.Fatalf("create md failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	rrDel := doReq(t, h, srv.Token, "DELETE", "/api/article/vault/file?path=2026/%E6%96%B0%E5%BB%BA%E7%AC%94%E8%AE%B0.md", nil)
	if rrDel.Code != 200 {
		t.Fatalf("delete md failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
}

func TestArticleVaultMultiDirAddSwitchRemove(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	v1 := filepath.Join(t.TempDir(), "handraw-chat")
	v2 := filepath.Join(t.TempDir(), "obsidian-notes")
	v3 := filepath.Join(t.TempDir(), "weibo-data")
	_ = os.MkdirAll(v1, 0o755)
	_ = os.MkdirAll(v2, 0o755)
	_ = os.MkdirAll(v3, 0o755)
	_ = os.WriteFile(filepath.Join(v1, "chat.md"), []byte("# Chat Note"), 0o644)
	_ = os.WriteFile(filepath.Join(v2, "note.md"), []byte("# Obsidian Note"), 0o644)
	_ = os.WriteFile(filepath.Join(v3, "post.md"), []byte("# Weibo Post"), 0o644)

	type vaultResp struct {
		Dir       string         `json:"dir"`
		Name      string         `json:"name"`
		FileCount int            `json:"fileCount"`
		Vaults    []vaultSummary `json:"vaults"`
	}

	// 1. Add first vault -> active & listed.
	rr1 := doReq(t, h, srv.Token, "POST", "/api/article/vault/vaults", map[string]any{"dir": v1})
	if rr1.Code != 200 {
		t.Fatalf("add v1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var res1 vaultResp
	_ = json.Unmarshal(rr1.Body.Bytes(), &res1)
	if res1.Name != "handraw-chat" || len(res1.Vaults) != 1 || !res1.Vaults[0].Active {
		t.Fatalf("unexpected v1 resp: %+v", res1)
	}

	// 2. Add second & third vaults (third without activating).
	rr2 := doReq(t, h, srv.Token, "POST", "/api/article/vault/vaults", map[string]any{"dir": v2})
	if rr2.Code != 200 {
		t.Fatalf("add v2 failed: %d %s", rr2.Code, rr2.Body.String())
	}
	rr3 := doReq(t, h, srv.Token, "POST", "/api/article/vault/vaults", map[string]any{"dir": v3, "activate": false})
	if rr3.Code != 200 {
		t.Fatalf("add v3 failed: %d %s", rr3.Code, rr3.Body.String())
	}
	var res3 vaultResp
	_ = json.Unmarshal(rr3.Body.Bytes(), &res3)
	if res3.Name != "obsidian-notes" || len(res3.Vaults) != 3 {
		t.Fatalf("expected active=obsidian-notes and 3 vaults, got %+v", res3)
	}

	// 3. Switch back to v1 via /api/article/vault/root (no duplication).
	rrSwitch := doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": v1})
	if rrSwitch.Code != 200 {
		t.Fatalf("switch v1 failed: %d %s", rrSwitch.Code, rrSwitch.Body.String())
	}
	var resSw vaultResp
	_ = json.Unmarshal(rrSwitch.Body.Bytes(), &resSw)
	if resSw.Name != "handraw-chat" || len(resSw.Vaults) != 3 {
		t.Fatalf("expected active=handraw-chat and still 3 vaults, got %+v", resSw)
	}

	// 4. Remove active vault v1 -> auto-switches to remaining v2, and disk files in v1 stay untouched!
	rrRem1 := doReq(t, h, srv.Token, "DELETE", "/api/article/vault/vaults", map[string]any{"dir": v1})
	if rrRem1.Code != 200 {
		t.Fatalf("remove v1 failed: %d %s", rrRem1.Code, rrRem1.Body.String())
	}
	var resRem1 vaultResp
	_ = json.Unmarshal(rrRem1.Body.Bytes(), &resRem1)
	if resRem1.Name != "obsidian-notes" || len(resRem1.Vaults) != 2 {
		t.Fatalf("expected fallback to obsidian-notes with 2 vaults, got %+v", resRem1)
	}
	if _, err := os.Stat(filepath.Join(v1, "chat.md")); err != nil {
		t.Fatalf("removing vault must NEVER delete disk files: %v", err)
	}

	// 5. Remove remaining vaults -> falls back gracefully to default <WorksDir>/articles.
	_ = doReq(t, h, srv.Token, "DELETE", "/api/article/vault/vaults", map[string]any{"dir": v2})
	rrRemLast := doReq(t, h, srv.Token, "DELETE", "/api/article/vault/vaults", map[string]any{"dir": v3})
	if rrRemLast.Code != 200 {
		t.Fatalf("remove last failed: %d %s", rrRemLast.Code, rrRemLast.Body.String())
	}
	var resLast vaultResp
	_ = json.Unmarshal(rrRemLast.Body.Bytes(), &resLast)
	if resLast.Name != "articles" || len(resLast.Vaults) != 1 || !resLast.Vaults[0].IsDefault {
		t.Fatalf("expected fallback to default articles vault, got %+v", resLast)
	}
}

func TestArticleVaultFolderMkdirRenameDuplicateDeleteAndSecurity(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	vault := t.TempDir()
	_ = doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vault})

	// 1. Create empty nested folder -> visible in tree!
	rrMk := doReq(t, h, srv.Token, "POST", "/api/article/vault/mkdir", map[string]any{"path": "2026/灵感草稿"})
	if rrMk.Code != 200 {
		t.Fatalf("mkdir failed: %d %s", rrMk.Code, rrMk.Body.String())
	}
	rrTree := doReq(t, h, srv.Token, "GET", "/api/article/vault/tree", nil)
	if !strings.Contains(rrTree.Body.String(), "灵感草稿") {
		t.Fatalf("expected empty created folder visible in tree, got %s", rrTree.Body.String())
	}

	// 2. Reject path traversal & hidden dir creation.
	if rrBad := doReq(t, h, srv.Token, "POST", "/api/article/vault/mkdir", map[string]any{"path": "../escape"}); rrBad.Code != 400 {
		t.Fatalf("expected 400 on mkdir traversal, got %d", rrBad.Code)
	}
	if rrHid := doReq(t, h, srv.Token, "POST", "/api/article/vault/mkdir", map[string]any{"path": ".hidden"}); rrHid.Code != 400 {
		t.Fatalf("expected 400 on hidden mkdir, got %d", rrHid.Code)
	}

	// 3. Create note with meta inside 2026/灵感草稿, then rename file -> meta migrates!
	_ = doReq(t, h, srv.Token, "PUT", "/api/article/vault/file", map[string]any{
		"path":    "2026/灵感草稿/草稿一.md",
		"content": "# 草稿一\n\n测试正文",
		"meta":    map[string]any{"style": "FA-099"},
	})
	rrRenFile := doReq(t, h, srv.Token, "POST", "/api/article/vault/rename", map[string]any{
		"from": "2026/灵感草稿/草稿一.md",
		"to":   "2026/灵感草稿/正式稿",
	})
	if rrRenFile.Code != 200 || !strings.Contains(rrRenFile.Body.String(), "2026/灵感草稿/正式稿.md") {
		t.Fatalf("rename file failed: %d %s", rrRenFile.Code, rrRenFile.Body.String())
	}

	// 4. Rename parent folder -> meta still migrates!
	rrRenDir := doReq(t, h, srv.Token, "POST", "/api/article/vault/rename", map[string]any{
		"from": "2026/灵感草稿",
		"to":   "2026/已归档",
	})
	if rrRenDir.Code != 200 {
		t.Fatalf("rename dir failed: %d %s", rrRenDir.Code, rrRenDir.Body.String())
	}
	rrRead := doReq(t, h, srv.Token, "GET", "/api/article/vault/file?path=2026/%E5%B7%B2%E5%BD%92%E6%A1%A3/%E6%AD%A3%E5%BC%8F%E7%A8%BF.md", nil)
	if rrRead.Code != 200 || !strings.Contains(rrRead.Body.String(), "FA-099") {
		t.Fatalf("expected migrated meta FA-099 after folder rename, got %d %s", rrRead.Code, rrRead.Body.String())
	}

	// 5. Duplicate file -> creates 正式稿 副本.md.
	rrDup := doReq(t, h, srv.Token, "POST", "/api/article/vault/duplicate", map[string]any{"path": "2026/已归档/正式稿.md"})
	if rrDup.Code != 200 || !strings.Contains(rrDup.Body.String(), "正式稿 副本.md") {
		t.Fatalf("duplicate failed: %d %s", rrDup.Code, rrDup.Body.String())
	}

	// 6. Delete folder cleanly (and refuse deleting root).
	if rrDelRoot := doReq(t, h, srv.Token, "DELETE", "/api/article/vault/dir?path=", nil); rrDelRoot.Code != 400 {
		t.Fatalf("expected 400 deleting root dir, got %d", rrDelRoot.Code)
	}
	rrDelDir := doReq(t, h, srv.Token, "DELETE", "/api/article/vault/dir?path=2026/%E5%B7%B2%E5%BD%92%E6%A1%A3", nil)
	if rrDelDir.Code != 200 {
		t.Fatalf("delete dir failed: %d %s", rrDelDir.Code, rrDelDir.Body.String())
	}
	if _, err := os.Stat(filepath.Join(vault, "2026", "已归档")); !os.IsNotExist(err) {
		t.Fatalf("expected folder removed from disk")
	}
}

func TestArticleVaultMultiFormatPreviewRenameAndDelete(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	vault := t.TempDir()
	_ = os.MkdirAll(filepath.Join(vault, "media"), 0o755)
	_ = os.WriteFile(filepath.Join(vault, "media", "cover.webp"), []byte("RIFF\x00\x00\x00\x00WEBP"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "media", "clip.mp4"), []byte("\x00\x00\x00\x18ftypmp42"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "media", "voice.mp3"), []byte("ID3\x03\x00"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "media", "paper.pdf"), []byte("%PDF-1.7\n"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "media", "data.json"), []byte(`{"ok":true,"count":3}`), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "media", "raw.bin"), []byte{0x00, 0x01, 0x02}, 0o644)

	rrRoot := doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vault})
	if rrRoot.Code != 200 {
		t.Fatalf("set root failed: %d %s", rrRoot.Code, rrRoot.Body.String())
	}
	var rootRes struct {
		FileCount int         `json:"fileCount"`
		NoteCount int         `json:"noteCount"`
		Tree      []vaultNode `json:"tree"`
	}
	_ = json.Unmarshal(rrRoot.Body.Bytes(), &rootRes)
	if rootRes.FileCount != 5 || rootRes.NoteCount != 0 {
		t.Fatalf("expected 5 supported media/text files (ignoring raw.bin), got fileCount=%d noteCount=%d", rootRes.FileCount, rootRes.NoteCount)
	}

	// Preview video
	rrVid := doReq(t, h, srv.Token, "GET", "/api/article/vault/preview?path=media/clip.mp4", nil)
	if rrVid.Code != 200 || !strings.Contains(rrVid.Body.String(), `"kind":"video"`) || !strings.Contains(rrVid.Body.String(), `/files/vault-asset?path=media%2Fclip.mp4`) {
		t.Fatalf("video preview failed: %d %s", rrVid.Code, rrVid.Body.String())
	}

	// Preview JSON text returns inline content
	rrJSON := doReq(t, h, srv.Token, "GET", "/api/article/vault/preview?path=media/data.json", nil)
	if rrJSON.Code != 200 || !strings.Contains(rrJSON.Body.String(), `"kind":"text"`) || !strings.Contains(rrJSON.Body.String(), `\"count\":3`) {
		t.Fatalf("json preview failed: %d %s", rrJSON.Code, rrJSON.Body.String())
	}

	// Reject unsupported file and traversal in preview
	if rrBin := doReq(t, h, srv.Token, "GET", "/api/article/vault/preview?path=media/raw.bin", nil); rrBin.Code != 400 {
		t.Fatalf("expected 400 for unsupported binary preview, got %d", rrBin.Code)
	}
	if rrEsc := doReq(t, h, srv.Token, "GET", "/api/article/vault/preview?path=../secret.txt", nil); rrEsc.Code != 400 {
		t.Fatalf("expected 400 for traversal preview, got %d", rrEsc.Code)
	}

	// Serve /files/vault-asset sets proper Content-Type for webp & mp4, including relative fromNote & percent-encoded spaces
	_ = os.MkdirAll(filepath.Join(vault, "posts", "assets"), 0o755)
	_ = os.WriteFile(filepath.Join(vault, "posts", "assets", "my clip.mp4"), []byte("\x00\x00\x00\x18ftypmp42data"), 0o644)
	rrAsset := doReq(t, h, srv.Token, "GET", "/files/vault-asset?path=media/clip.mp4", nil)
	if rrAsset.Code != 200 || !strings.Contains(rrAsset.Header().Get("Content-Type"), "video/mp4") {
		t.Fatalf("expected video/mp4 Content-Type, got %d %q", rrAsset.Code, rrAsset.Header().Get("Content-Type"))
	}
	rrRelEnc := doReq(t, h, srv.Token, "GET", "/files/vault-asset?path=assets/my%2520clip.mp4&from=posts/demo.md", nil)
	if rrRelEnc.Code != 200 || !strings.Contains(rrRelEnc.Header().Get("Content-Type"), "video/mp4") {
		t.Fatalf("expected note-relative percent-encoded video/mp4, got %d %q", rrRelEnc.Code, rrRelEnc.Header().Get("Content-Type"))
	}

	// Rename image without extension keeps .webp (does NOT append .md!)
	rrRen := doReq(t, h, srv.Token, "POST", "/api/article/vault/rename", map[string]any{
		"from": "media/cover.webp",
		"to":   "media/banner",
	})
	if rrRen.Code != 200 || !strings.Contains(rrRen.Body.String(), `"to":"media/banner.webp"`) {
		t.Fatalf("expected media/banner.webp after rename, got %d %s", rrRen.Code, rrRen.Body.String())
	}

	// Delete media file works cleanly, unsupported binary refused
	if rrDelBin := doReq(t, h, srv.Token, "DELETE", "/api/article/vault/file?path=media/raw.bin", nil); rrDelBin.Code != 400 {
		t.Fatalf("expected 400 deleting unsupported binary, got %d", rrDelBin.Code)
	}
	if rrDelImg := doReq(t, h, srv.Token, "DELETE", "/api/article/vault/file?path=media/banner.webp", nil); rrDelImg.Code != 200 {
		t.Fatalf("expected 200 deleting banner.webp, got %d %s", rrDelImg.Code, rrDelImg.Body.String())
	}
}

func TestArticleVaultWriteMetaPersistsCoverWithoutTouchingMarkdown(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	vault := t.TempDir()
	mdPath := filepath.Join(vault, "now", "demo.md")
	_ = os.MkdirAll(filepath.Dir(mdPath), 0o755)
	origBody := "# 持久化测试\n\n原文内容保持不变。"
	if err := os.WriteFile(mdPath, []byte(origBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if rr := doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vault}); rr.Code != 200 {
		t.Fatalf("set root failed: %d %s", rr.Code, rr.Body.String())
	}

	// Persist cover slot metadata via PUT /api/article/vault/meta.
	rrMeta := doReq(t, h, srv.Token, "PUT", "/api/article/vault/meta", map[string]any{
		"path": "now/demo.md",
		"meta": map[string]any{
			"title": "持久化测试",
			"slots": []map[string]any{
				{"id": "slot_cover", "role": "cover", "title": "文章封面", "imagePath": "E:/works/cover_01.png"},
			},
		},
	})
	if rrMeta.Code != 200 {
		t.Fatalf("PUT /api/article/vault/meta failed: %d %s", rrMeta.Code, rrMeta.Body.String())
	}

	// Verify .md content on disk was NOT touched.
	diskBytes, err := os.ReadFile(mdPath)
	if err != nil || string(diskBytes) != origBody {
		t.Fatalf("expected .md untouched, err=%v got=%q", err, string(diskBytes))
	}

	// Simulate app restart / reopening the file: GET /api/article/vault/file returns saved cover slot.
	rrRead := doReq(t, h, srv.Token, "GET", "/api/article/vault/file?path=now/demo.md", nil)
	if rrRead.Code != 200 || !strings.Contains(rrRead.Body.String(), "E:/works/cover_01.png") {
		t.Fatalf("expected persisted cover imagePath in GET /api/article/vault/file, got %d %s", rrRead.Code, rrRead.Body.String())
	}
}

func TestArticleVaultImportImageFromSourceAndDataURL(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	vault := t.TempDir()
	mdPath := filepath.Join(vault, "now", "My Demo.md")
	_ = os.MkdirAll(filepath.Dir(mdPath), 0o755)
	if err := os.WriteFile(mdPath, []byte("# My Demo\n\nBody text."), 0o644); err != nil {
		t.Fatal(err)
	}
	if rr := doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vault}); rr.Code != 200 {
		t.Fatalf("set root failed: %d %s", rr.Code, rr.Body.String())
	}

	// Minimal valid PNG header bytes.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	extDir := t.TempDir()
	srcImg := filepath.Join(extDir, "sketch sample.png")
	if err := os.WriteFile(srcImg, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Import from external sourcePath -> copied under now/assets/My-Demo/ with space-free path.
	rrSrc := doReq(t, h, srv.Token, "POST", "/api/article/vault/import-image", map[string]any{
		"notePath":   "now/My Demo.md",
		"sourcePath": srcImg,
		"alt":        "架构草图",
	})
	if rrSrc.Code != 200 {
		t.Fatalf("import-image sourcePath failed: %d %s", rrSrc.Code, rrSrc.Body.String())
	}
	var resSrc struct {
		OK        bool   `json:"ok"`
		RelPath   string `json:"relPath"`
		VaultPath string `json:"vaultPath"`
		AbsPath   string `json:"absPath"`
		Markdown  string `json:"markdown"`
	}
	if err := json.Unmarshal(rrSrc.Body.Bytes(), &resSrc); err != nil {
		t.Fatal(err)
	}
	if !resSrc.OK || !strings.HasPrefix(resSrc.RelPath, "assets/My-Demo/sketch-sample-") || !strings.HasSuffix(resSrc.RelPath, ".png") {
		t.Fatalf("unexpected relPath: %+v", resSrc)
	}
	if strings.Contains(resSrc.RelPath, " ") {
		t.Fatalf("relPath must not contain spaces: %q", resSrc.RelPath)
	}
	if resSrc.Markdown != "![架构草图]("+resSrc.RelPath+")" {
		t.Fatalf("unexpected markdown: %q", resSrc.Markdown)
	}
	if _, err := os.Stat(resSrc.AbsPath); err != nil {
		t.Fatalf("imported image missing on disk: %v", err)
	}
	// Verify /files/vault-asset serves the imported relative image cleanly!
	rrServe := doReq(t, h, srv.Token, "GET", "/files/vault-asset?path="+resSrc.RelPath+"&from=now/My%20Demo.md", nil)
	if rrServe.Code != 200 {
		t.Fatalf("expected /files/vault-asset 200 for imported image, got %d %s", rrServe.Code, rrServe.Body.String())
	}

	// 2. Import from dataUrl (clipboard paste / drag-drop).
	before, err := srv.DB.ListDocs("asset", true)
	if err != nil {
		t.Fatal(err)
	}
	dataURL := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="
	rrData := doReq(t, h, srv.Token, "POST", "/api/article/vault/import-image", map[string]any{
		"notePath": "now/My Demo.md",
		"dataUrl":  dataURL,
		"filename": "paste.png",
	})
	if rrData.Code != 200 {
		t.Fatalf("import-image dataUrl failed: %d %s", rrData.Code, rrData.Body.String())
	}
	if !strings.Contains(rrData.Body.String(), `"relPath":"assets/My-Demo/paste-`) {
		t.Fatalf("unexpected dataUrl response: %s", rrData.Body.String())
	}

	after, err := srv.DB.ListDocs("asset", true)
	if err != nil || len(after) != len(before) {
		t.Fatalf("article paste changed gallery: %d -> %d, err=%v", len(before), len(after), err)
	}

	// 3. Reject path traversal notePath.
	rrEsc := doReq(t, h, srv.Token, "POST", "/api/article/vault/import-image", map[string]any{
		"notePath": "../escape.md",
		"dataUrl":  dataURL,
	})
	if rrEsc.Code != 400 {
		t.Fatalf("expected 400 on traversal notePath, got %d %s", rrEsc.Code, rrEsc.Body.String())
	}
}

func TestArticleVaultDotDirectoriesVisibilityAndAccess(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	vault := t.TempDir()
	_ = os.MkdirAll(filepath.Join(vault, ".agents", "skills", "voice"), 0o755)
	_ = os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o755)
	_ = os.MkdirAll(filepath.Join(vault, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(vault, ".agents", "skills", "voice", "SKILL.md"), []byte("# Voice Skill\n\n保持自然。"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, ".obsidian", "app.json"), []byte(`{"strictLineBreaks":false}`), 0o644)
	_ = os.WriteFile(filepath.Join(vault, ".git", "config"), []byte("[core]\n\tbare = false\n"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, ".DS_Store"), []byte("junk"), 0o644)
	_ = os.WriteFile(filepath.Join(vault, "README.md"), []byte("# Hi"), 0o644)

	rrRoot := doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vault, "includeHidden": true})
	if rrRoot.Code != 200 {
		t.Fatalf("set root failed: %d %s", rrRoot.Code, rrRoot.Body.String())
	}
	var res struct {
		IncludeHidden bool        `json:"includeHidden"`
		Tree          []vaultNode `json:"tree"`
	}
	_ = json.Unmarshal(rrRoot.Body.Bytes(), &res)
	if !res.IncludeHidden {
		t.Fatalf("expected includeHidden=true")
	}
	names := make([]string, 0, len(res.Tree))
	for _, n := range res.Tree {
		names = append(names, n.Name)
		if n.Name == ".agents" || n.Name == ".obsidian" {
			if !n.Hidden {
				t.Fatalf("expected dot dir %s to be marked hidden=true", n.Name)
			}
		}
		if n.Name == ".git" || n.Name == ".DS_Store" {
			t.Fatalf("VCS/OS junk %s must still be excluded from tree", n.Name)
		}
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, ".agents") || !strings.Contains(joined, ".obsidian") {
		t.Fatalf("expected .agents and .obsidian visible with hidden=1, got %v", names)
	}

	// GET /api/article/vault/tree without hidden=1 keeps dot dirs hidden by default.
	rrDef := doReq(t, h, srv.Token, "GET", "/api/article/vault/tree", nil)
	if strings.Contains(rrDef.Body.String(), ".agents") || strings.Contains(rrDef.Body.String(), ".obsidian") {
		t.Fatalf("expected default tree without hidden=1 to hide dot dirs, got %s", rrDef.Body.String())
	}
	rrHid := doReq(t, h, srv.Token, "GET", "/api/article/vault/tree?hidden=1", nil)
	if !strings.Contains(rrHid.Body.String(), ".agents") || !strings.Contains(rrHid.Body.String(), ".obsidian") {
		t.Fatalf("expected tree?hidden=1 to show dot dirs, got %s", rrHid.Body.String())
	}

	// Preview & @context work on .obsidian/.agents, while .git remains strictly blocked.
	rrPrev := doReq(t, h, srv.Token, "GET", "/api/article/vault/preview?path=.obsidian/app.json", nil)
	if rrPrev.Code != 200 || !strings.Contains(rrPrev.Body.String(), "strictLineBreaks") {
		t.Fatalf("expected preview of .obsidian/app.json to succeed, got %d %s", rrPrev.Code, rrPrev.Body.String())
	}
	rrGit := doReq(t, h, srv.Token, "GET", "/api/article/vault/preview?path=.git/config", nil)
	if rrGit.Code != 400 {
		t.Fatalf("expected .git/config preview to be rejected with 400, got %d %s", rrGit.Code, rrGit.Body.String())
	}
	ctxRefs := resolveArticleContextRefs(vault, []string{".agents/skills/voice/SKILL.md", ".git/config"})
	if len(ctxRefs) != 1 || ctxRefs[0].Path != ".agents/skills/voice/SKILL.md" {
		t.Fatalf("expected @context to resolve .agents file and reject .git, got %+v", ctxRefs)
	}
}
