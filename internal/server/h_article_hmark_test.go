package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeTinyHmarkPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func setupTempHmarkProject(t *testing.T) (projDir, cfgDir string) {
	t.Helper()
	root := t.TempDir()
	projDir = filepath.Join(root, "tutorial-demo")
	cfgDir = filepath.Join(root, "mark-home")
	if err := os.MkdirAll(filepath.Join(projDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(projDir, "exports"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	raw1 := makeTinyHmarkPNG(t, color.RGBA{220, 90, 60, 255})
	raw2 := makeTinyHmarkPNG(t, color.RGBA{60, 120, 220, 255})
	exp1 := makeTinyHmarkPNG(t, color.RGBA{240, 200, 80, 255})

	if err := os.WriteFile(filepath.Join(projDir, "assets", "item-1.png"), raw1, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "assets", "item-2.png"), raw2, 0o644); err != nil {
		t.Fatal(err)
	}
	expPath := filepath.Join(projDir, "exports", "01_登录引导页.png")
	if err := os.WriteFile(expPath, exp1, 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	_ = os.Chtimes(expPath, now, now)

	manifest := map[string]any{
		"version":     1,
		"id":          "proj-demo",
		"name":        "手绘风发布教程",
		"description": "演示如何从截图快速写教程",
		"dir":         projDir,
		"sections": []any{
			map[string]any{"id": "sec-1", "title": "快速上手", "x": 0, "y": 0, "width": 1200, "height": 900},
		},
		"notes": []any{
			map[string]any{"id": "note-1", "title": "写作提醒", "text": "先登录账号再发布文章", "color": "yellow"},
		},
		"tables": []any{
			map[string]any{
				"id":      "tbl-1",
				"title":   "步骤对比",
				"columns": []any{map[string]any{"id": "c1", "title": "步骤"}, map[string]any{"id": "c2", "title": "说明"}},
				"rows": []any{
					map[string]any{"cells": map[string]any{
						"c1": map[string]any{"text": "第1步"},
						"c2": map[string]any{"text": "点击右上角登录"},
					}},
				},
			},
		},
		"items": []any{
			map[string]any{
				"id":        "item-1",
				"title":     "登录引导页",
				"assetFile": "assets/item-1.png",
				"boardX":    60,
				"boardY":    60,
				"updatedAt": now.Add(-1 * time.Minute).Format(time.RFC3339),
				"doc": map[string]any{
					"canvas": map[string]any{"width": 24, "height": 24, "frame": "paper"},
					"annotations": []any{
						map[string]any{
							"id":     "a1",
							"type":   "note",
							"number": 1,
							"label": map[string]any{
								"text":       "点这里输入密码",
								"fontFamily": "marker",
							},
						},
					},
				},
			},
			map[string]any{
				"id":        "item-2",
				"title":     "工作台首页",
				"assetFile": "assets/item-2.png",
				"boardX":    420,
				"boardY":    60,
				"updatedAt": now.Add(-1 * time.Minute).Format(time.RFC3339),
				"doc": map[string]any{
					"canvas":      map[string]any{"width": 24, "height": 24, "frame": "none"},
					"annotations": []any{},
				},
			},
		},
	}
	b, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(projDir, hmarkManifestName), b, 0o644); err != nil {
		t.Fatal(err)
	}

	ws := map[string]any{
		"activeProjectId": "proj-demo",
		"recentProjects": []any{
			map[string]any{
				"id":        "proj-demo",
				"name":      "手绘风发布教程",
				"dir":       projDir,
				"itemCount": 2,
				"noteCount": 1,
				"updatedAt": now.Format(time.RFC3339),
			},
		},
	}
	wb, _ := json.MarshalIndent(ws, "", "  ")
	if err := os.WriteFile(filepath.Join(cfgDir, "workspace.json"), wb, 0o644); err != nil {
		t.Fatal(err)
	}
	return projDir, cfgDir
}

func TestArticleHmarkInspectPreviewImportAndHarness(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	projDir, cfgDir := setupTempHmarkProject(t)
	t.Setenv("HANDRAW_MARK_HOME", cfgDir)
	t.Setenv("HANDRAW_MARK_EXE", filepath.Join(t.TempDir(), "missing-handraw-mark.exe"))

	// Prepare article vault with a note.
	vaultDir := t.TempDir()
	if rr := doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vaultDir}); rr.Code != 200 {
		t.Fatalf("set vault root failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, srv.Token, "PUT", "/api/article/vault/file", map[string]any{
		"path":    "guides/demo.md",
		"content": "# 测试教程\n",
	}); rr.Code != 200 {
		t.Fatalf("write note failed: %d %s", rr.Code, rr.Body.String())
	}

	// 1. Recent projects endpoint
	rrRecent := doReq(t, h, srv.Token, "GET", "/api/article/vault/hmark-recent", nil)
	if rrRecent.Code != 200 {
		t.Fatalf("hmark-recent failed: %d %s", rrRecent.Code, rrRecent.Body.String())
	}
	var recentResp struct {
		Projects []hmarkProjectRef `json:"projects"`
	}
	_ = json.Unmarshal(rrRecent.Body.Bytes(), &recentResp)
	if len(recentResp.Projects) != 1 || recentResp.Projects[0].Name != "手绘风发布教程" {
		t.Fatalf("unexpected recent projects: %+v", recentResp)
	}

	// 2. Inspect project.hmark.json (accepting manifest path with quotes too)
	rrInspect := doReq(t, h, srv.Token, "POST", "/api/article/vault/inspect-hmark", map[string]any{
		"projectPath": `"` + filepath.Join(projDir, hmarkManifestName) + `"`,
	})
	if rrInspect.Code != 200 {
		t.Fatalf("inspect-hmark failed: %d %s", rrInspect.Code, rrInspect.Body.String())
	}
	var insp hmarkInspectSummary
	if err := json.Unmarshal(rrInspect.Body.Bytes(), &insp); err != nil {
		t.Fatal(err)
	}
	if insp.Name != "手绘风发布教程" || len(insp.Items) != 2 || len(insp.Notes) != 1 {
		t.Fatalf("unexpected inspect summary: %+v", insp)
	}
	if insp.Items[0].SectionTitle != "快速上手" || !insp.Items[0].RenderedAvailable {
		t.Fatalf("expected item 1 in section 快速上手 and fresh export available, got %+v", insp.Items[0])
	}
	if len(insp.Items[0].CalloutTexts) != 1 || !strings.Contains(insp.Items[0].CalloutTexts[0], "点这里输入密码") {
		t.Fatalf("expected callout text, got %+v", insp.Items[0].CalloutTexts)
	}

	// 3. Preview endpoint serves valid item & rejects unknown item
	reqPrev, _ := http.NewRequest("GET", insp.Items[0].PreviewURL, nil)
	reqPrev.Header.Set("X-Handraw-Token", srv.Token)
	rrPrev := httptest.NewRecorder()
	h.ServeHTTP(rrPrev, reqPrev)
	if rrPrev.Code != 200 || rrPrev.Body.Len() == 0 {
		t.Fatalf("expected preview 200, got %d", rrPrev.Code)
	}
	reqBad, _ := http.NewRequest("GET", "/files/hmark-preview?dir="+projDir+"&itemId=nope", nil)
	reqBad.Header.Set("X-Handraw-Token", srv.Token)
	rrBad := httptest.NewRecorder()
	h.ServeHTTP(rrBad, reqBad)
	if rrBad.Code != 404 {
		t.Fatalf("expected 404 on bad itemId, got %d", rrBad.Code)
	}

	// 4. Import selected items in custom reverse order into note ./assets/<slug>/
	rrImp := doReq(t, h, srv.Token, "POST", "/api/article/vault/import-hmark", map[string]any{
		"projectPath": projDir,
		"notePath":    "guides/demo.md",
		"itemIds":     []string{"item-2", "item-1"},
		"variant":     "rendered",
	})
	if rrImp.Code != 200 {
		t.Fatalf("import-hmark failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Count int              `json:"count"`
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)
	if impResp.Count != 2 || len(impResp.Items) != 2 {
		t.Fatalf("unexpected import response: %+v", impResp)
	}
	if asString(impResp.Items[0]["itemId"]) != "item-2" || asString(impResp.Items[1]["itemId"]) != "item-1" {
		t.Fatalf("expected requested item order preserved, got %+v", impResp.Items)
	}
	rel0 := asString(impResp.Items[0]["relPath"])
	if !strings.HasPrefix(rel0, "assets/demo/") {
		t.Fatalf("expected obsidian-compatible relative path under assets/demo/, got %q", rel0)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "guides", filepath.FromSlash(rel0))); err != nil {
		t.Fatalf("expected copied image in vault: %v", err)
	}

	// 5. AI Harness pre-fetch + read_hmark_project + import_hmark_images
	tracker := &harnessResearchTracker{
		VaultDir:   vaultDir,
		ActiveFile: "guides/demo.md",
		ToolMode:   "workspace-write",
	}
	pre := srv.preFetchInstructionHmarkProjects(context.Background(), "请帮我根据 "+projDir+" 写一篇教程", tracker)
	if !strings.Contains(pre, "<handraw_mark_project") || !strings.Contains(pre, "点这里输入密码") || !strings.Contains(pre, "先登录账号再发布文章") {
		t.Fatalf("expected pre-fetched hmark context with callout & note, got %s", pre)
	}
	if len(tracker.Steps) != 1 || tracker.Steps[0].Tool != "read_hmark_project" || !tracker.Steps[0].OK {
		t.Fatalf("expected recorded research step, got %+v", tracker.Steps)
	}

	readOut := srv.executeSingleHarnessTool(context.Background(), harnessToolCall{Tool: "read_hmark_project"}, tracker, 1)
	if !strings.Contains(readOut, "手绘风发布教程") || !strings.Contains(readOut, "步骤对比") {
		t.Fatalf("expected default active hmark project read, got %s", readOut)
	}

	impOut := srv.executeSingleHarnessTool(context.Background(), harnessToolCall{
		Tool:    "import_hmark_images",
		ItemIDs: []string{"item-1"},
	}, tracker, 2)
	if !strings.Contains(impOut, "![登录引导页](assets/demo/") || !tracker.VaultModified {
		t.Fatalf("expected harness import_hmark_images markdown, got %s", impOut)
	}

	// 6. CLI pretty-printed multi-object JSON with noisy leading/trailing Chromium stderr logs
	noisyOut := "[INFO] launching headless renderer\n{\n  \"ok\": true,\n  \"count\": 2,\n  \"files\": [\n    {\"itemId\": \"item-1\", \"output\": \"a.png\"},\n    {\"itemId\": \"item-2\", \"output\": \"b.png\"}\n  ]\n}\n[INFO] done\n"
	cliParsed, pErr := parseHmarkCLIExportJSON(noisyOut)
	if pErr != nil || !cliParsed.OK || len(cliParsed.Files) != 2 || cliParsed.Files[1].ItemID != "item-2" {
		t.Fatalf("expected parseHmarkCLIExportJSON to parse top-level object cleanly, got %+v err=%v", cliParsed, pErr)
	}
}
