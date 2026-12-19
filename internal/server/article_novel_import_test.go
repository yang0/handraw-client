package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func buildMinimalTestEpub(t *testing.T, title string, chapters [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry("mimetype", "application/epub+zip")
	writeEntry("META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`)
	var manifest, spine strings.Builder
	for i, ch := range chapters {
		id := fmt.Sprintf("ch%d", i+1)
		href := fmt.Sprintf("%s.xhtml", id)
		fmt.Fprintf(&manifest, `<item id="%s" href="%s" media-type="application/xhtml+xml"/>`, id, href)
		fmt.Fprintf(&spine, `<itemref idref="%s"/>`, id)
		writeEntry("OEBPS/"+href, fmt.Sprintf(`<html><head><title>%s</title></head><body><h1>%s</h1><p>%s</p></body></html>`, ch[0], ch[0], ch[1]))
	}
	writeEntry("OEBPS/content.opf", fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>%s</dc:title></metadata>
  <manifest>%s</manifest>
  <spine>%s</spine>
</package>`, title, manifest.String(), spine.String()))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestArticleNovelCleanAndAdaptiveSplit(t *testing.T) {
	body1 := strings.Repeat("山风吹过青石小路，少年背着竹筐缓步前行。", 18)
	body2 := strings.Repeat("七玄门山门巍峨耸立，试炼弟子排成长龙。", 18)
	body3 := strings.Repeat("墨大夫轻捻长须，目光如炬地打量着众人。", 18)

	raw := "制作说明：本书由知轩藏书整理，仅供个人学习，请勿用于商业。\n\n目录\n第1章 山边小村\n第2章 七玄门\n第3章 墨大夫\n第4章 药园\n第5章 神秘小瓶\n\n" +
		"第1章 山边小村\n" + body1 + "\n求推荐票\n本章完\n\n" +
		"第2章 七玄门\n" + body2 + "\n请记住本站域名 www.example.com\n\n" +
		"第3章 墨大夫\n" + body3

	cleaned, skippedTOC, skippedBoiler := cleanNovelTextForSplit(raw, true)
	if !skippedBoiler {
		t.Fatalf("expected leading boilerplate to be skipped")
	}
	if skippedTOC < 5 {
		t.Fatalf("expected leading TOC to be skipped, got %d", skippedTOC)
	}
	if strings.Contains(cleaned, "求推荐票") || strings.Contains(cleaned, "请记住本站域名") {
		t.Fatalf("expected piracy ad lines removed, got: %s", cleaned[:min(200, len(cleaned))])
	}
	res, full := runAdaptiveNovelSplit(cleaned, "auto", "", 3000)
	if res.Strategy != "cn_chapter" || res.Confidence != "high" {
		t.Fatalf("expected cn_chapter high confidence, got strategy=%s conf=%s", res.Strategy, res.Confidence)
	}
	if len(full) != 3 {
		t.Fatalf("expected 3 chapters, got %d: %+v", len(full), full)
	}
	if !strings.Contains(full[0].Title, "山边小村") || !strings.Contains(full[2].Title, "墨大夫") {
		t.Fatalf("unexpected titles: %+v", full)
	}
}

func TestArticleNovelNonStandardAndUnstructured(t *testing.T) {
	// Bracket heading format (without leading "第" which matches cn_chapter)
	p := strings.Repeat("夜色如墨，雨滴敲打着窗棂，屋里只有一盏孤灯摇曳。", 16)
	raw := "【雨夜孤灯】\n" + p + "\n\n【黎明破晓】\n" + p + "\n\n【故人归来】\n" + p
	res, full := runAdaptiveNovelSplit(raw, "auto", "", 3000)
	if res.Strategy != "bracket_heading" || len(full) != 3 {
		t.Fatalf("expected bracket_heading 3 chapters, got %s len=%d", res.Strategy, len(full))
	}

	// Giant single line with zero line breaks
	giant := strings.Repeat("林清秋站在天台边缘，望着远处灯火通明的城市夜景，心中百感交集。", 350) // ~10,500 runes
	resG, fullG := runAdaptiveNovelSplit(giant, "auto", "", 3000)
	if resG.Strategy != "length" || len(fullG) < 3 {
		t.Fatalf("expected length split >=3 segments for giant line, got %s len=%d", resG.Strategy, len(fullG))
	}

	// Custom regex for weird star headings
	weird := "★ 第一幕 觉醒 ★\n" + p + "\n★ 第二幕 启程 ★\n" + p
	resW, fullW := runAdaptiveNovelSplit(weird, "regex", `^\s*★.+★\s*$`, 3000)
	if resW.Strategy != "regex" || len(fullW) != 2 {
		t.Fatalf("expected regex 2 chapters, got %s len=%d", resW.Strategy, len(fullW))
	}
}

func TestArticleNovelExtractEpub(t *testing.T) {
	p := strings.Repeat("星海深处传来微弱的脉冲信号。", 20)
	epubBytes := buildMinimalTestEpub(t, "星海纪元", [][2]string{
		{"第一章 唤醒", p},
		{"第二章 跃迁", p},
	})
	title, text, err := extractEpubText(epubBytes)
	if err != nil {
		t.Fatalf("extractEpubText failed: %v", err)
	}
	if title != "星海纪元" {
		t.Fatalf("expected title 星海纪元, got %q", title)
	}
	if !strings.Contains(text, "## 第一章 唤醒") || !strings.Contains(text, "## 第二章 跃迁") {
		t.Fatalf("expected markdown headings in epub output, got:\n%s", text)
	}
}

func TestArticleNovelCommitIndexedExtractMergeSplitSync(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	vaultDir := t.TempDir()
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		st.ArticleVaultDirs = []string{vaultDir}
		return nil
	})

	h := srv.Handler()
	postJSON := func(ep string, payload any) map[string]any {
		t.Helper()
		rr := doReq(t, h, srv.Token, http.MethodPost, ep, payload)
		if rr.Code != 200 {
			t.Fatalf("%s -> %d: %s", ep, rr.Code, rr.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", ep, err)
		}
		return out
	}

	// 1. Small 3-chapter materialized book + AssetKit creation
	para := strings.Repeat("微风拂过院落，茶香袅袅升起。", 15)
	smallText := "第1章 初遇\n" + para + "\n\n第2章 误会\n" + para + "\n\n第3章 和解\n" + para
	prev := postJSON("/api/article/novel/preview-split", map[string]any{
		"title": "茶馆日常",
		"text":  smallText,
	})
	pid := asString(prev["previewId"])
	commit := postJSON("/api/article/novel/commit-import", map[string]any{
		"previewId":      pid,
		"title":          "茶馆日常",
		"createAssetKit": true,
		"defaultStyleId": "FH-031",
	})
	if asString(commit["mode"]) != "materialized" {
		t.Fatalf("expected materialized mode, got %+v", commit)
	}
	kitID := asString(commit["assetKitId"])
	if kitID == "" {
		t.Fatalf("expected auto-created assetKitId")
	}
	bookDir := asString(commit["bookDir"])
	ch1Path := asString(commit["firstChapterPath"])
	if ch1Path == "" {
		t.Fatalf("expected firstChapterPath")
	}

	// Sync chapter status into frontmatter
	syncRes := postJSON("/api/article/novel/sync-chapter-status", map[string]any{
		"chapterPath":    ch1Path,
		"status":         "done",
		"canvasId":       "cvs_demo_1",
		"doneImages":     8,
		"handoffSummary": "两人在茶馆化解误会。",
	})
	if syncRes["ok"] != true {
		t.Fatalf("sync failed: %+v", syncRes)
	}
	rawCh1, _ := os.ReadFile(filepath.Join(vaultDir, filepath.FromSlash(ch1Path)))
	meta1, _, _ := parseSimpleYAMLFrontmatter(string(rawCh1))
	if meta1["status"] != "done" || meta1["canvasId"] != "cvs_demo_1" || meta1["doneImages"] != "8" {
		t.Fatalf("unexpected ch1 frontmatter: %+v", meta1)
	}

	// List books & verify doneChapters=1
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/article/novel/books", nil)
	if rrList.Code != 200 {
		t.Fatalf("list books -> %d: %s", rrList.Code, rrList.Body.String())
	}
	var listRes struct {
		Items []struct {
			Title        string `json:"title"`
			DoneChapters int    `json:"doneChapters"`
			AssetKitID   string `json:"assetKitId"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rrList.Body.Bytes(), &listRes)
	if len(listRes.Items) != 1 || listRes.Items[0].DoneChapters != 1 || listRes.Items[0].AssetKitID != kitID {
		t.Fatalf("unexpected book list: %+v", listRes)
	}

	// Merge chapter 2 into chapter 1
	mergeRes := postJSON("/api/article/novel/merge-chapter", map[string]any{
		"chapterPath": bookDir + "/002-第2章 误会.md",
	})
	if asString(mergeRes["mergedIntoPath"]) != ch1Path {
		t.Fatalf("unexpected merge result: %+v", mergeRes)
	}

	// Split chapter 1 back into two
	splitRes := postJSON("/api/article/novel/split-chapter", map[string]any{
		"chapterPath": ch1Path,
		"splitOffset": 120,
		"newTitle":    "再会",
	})
	if asString(splitRes["newChapterPath"]) == "" {
		t.Fatalf("expected newChapterPath: %+v", splitRes)
	}

	// 2. Large 90-chapter novel -> indexed mode + lazy extract
	var big strings.Builder
	shortPara := strings.Repeat("风起云涌，长剑出鞘，四野寂静无声。", 18)
	for i := 1; i <= 90; i++ {
		fmt.Fprintf(&big, "第%d章 试炼%d\n%s\n\n", i, i, shortPara)
	}
	prevBig := postJSON("/api/article/novel/preview-split", map[string]any{
		"title": "万古剑尊",
		"text":  big.String(),
	})
	commitBig := postJSON("/api/article/novel/commit-import", map[string]any{
		"previewId": asString(prevBig["previewId"]),
		"title":     "万古剑尊",
	})
	if asString(commitBig["mode"]) != "indexed" {
		t.Fatalf("expected indexed mode for 90 chapters, got %+v", commitBig)
	}
	bigDir := asString(commitBig["bookDir"])
	// Both storage modes must remain readable when opened from the Novel tab.
	for _, tc := range []struct {
		dir   string
		count int
	}{{bookDir, 3}, {bigDir, 90}} {
		payload := map[string]any{"articleBookDir": tc.dir, "vaultDir": vaultDir, "targetDir": t.TempDir()}
		opened := postJSON("/api/novel-studio/migrate-article-book", payload)
		project := asString(opened["dir"])
		vols, _, err := buildNovelStudioTree(project, novelStudioDefaultAdaptation)
		if err != nil || len(vols) != 1 || len(vols[0].Chapters) != tc.count {
			t.Fatalf("studio tree %s: %v volumes=%d", tc.dir, err, len(vols))
		}
		again := postJSON("/api/novel-studio/migrate-article-book", payload)
		if again["existing"] != true || again["dir"] != project {
			t.Fatal("reopening created duplicate project")
		}
	}
	if len(srv.articleBooksInVault(vaultDir, true)) != 0 {
		t.Fatal("linked books still offered for import")
	}
	extRes := postJSON("/api/article/novel/extract-chapters", map[string]any{
		"bookDir": bigDir,
		"from":    0,
		"to":      2,
	})
	if int(extRes["count"].(float64)) != 3 {
		t.Fatalf("expected 3 extracted chapters, got %+v", extRes)
	}
	// Idempotent re-extract of same range still returns 3 without duplicating files.
	extRes2 := postJSON("/api/article/novel/extract-chapters", map[string]any{
		"bookDir": bigDir,
		"from":    0,
		"to":      2,
	})
	if int(extRes2["count"].(float64)) != 3 {
		t.Fatalf("expected 3 on re-extract, got %+v", extRes2)
	}
}

func TestArticleNovelPreserveLongChapters(t *testing.T) {
	first := "第一章 山门\n" + strings.Repeat("山间落雨。\n", 9000)
	second := "第二章 归途\n" + strings.Repeat("雨过天晴。\n", 8000)
	for _, tc := range []struct{ strategy, pattern string }{
		{"auto", ""}, {"regex", "^第.+章"}, {"regex", "["},
	} {
		for _, target := range []int{1000, 3000, 8000} {
			res, full := runAdaptiveNovelSplit(first+second, tc.strategy, tc.pattern, target)
			if len(full) != 2 || len(res.Chapters) != 2 || full[0].ByteStart != 0 || full[0].ByteEnd != len(first) || full[1].ByteStart != len(first) || full[1].ByteEnd != len(first+second) {
				t.Fatalf("%s target=%d: %s count=%d", tc.strategy, target, res.Strategy, len(full))
			}
		}
	}
	_, one := runAdaptiveNovelSplit(first, "auto", "", 3000)
	if len(one) != 1 || one[0].ByteEnd != len(first) {
		t.Fatalf("single chapter split into %d", len(one))
	}
}
