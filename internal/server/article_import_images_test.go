package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestExtractReadableMarkdownPreservesInlineImages(t *testing.T) {
	sample := `
		<div id="js_content">
			<h2>年底费用计提的核心原则</h2>
			<p>第一段正文说明权责发生制。</p>
			<img data-src="http://mmbiz.qpic.cn/mmbiz_png/abc123/640?wx_fmt=png" alt="配图一" />
			<p>第二段正文继续拆解。</p>
			<img src="https://res.wx.qq.com/mmbizwap/zh_CN/htmledition/images/pic/spacer.gif" />
			<img src="/uploads/chart.png" alt="图表" />
		</div>
	`
	md := extractReadableMarkdown(sample, "https://mp.weixin.qq.com/s/test")
	if !strings.Contains(md, "## 年底费用计提的核心原则") {
		t.Fatalf("expected heading preserved, got:\n%s", md)
	}
	if !strings.Contains(md, "![配图一](https://mmbiz.qpic.cn/mmbiz_png/abc123/640?wx_fmt=png)") {
		t.Fatalf("expected WeChat data-src upgraded to https inline image, got:\n%s", md)
	}
	if !strings.Contains(md, "![图表](https://mp.weixin.qq.com/uploads/chart.png)") {
		t.Fatalf("expected relative img resolved inline, got:\n%s", md)
	}
	if strings.Contains(md, "spacer.gif") {
		t.Fatalf("expected WeChat UI chrome spacer.gif filtered out, got:\n%s", md)
	}
	// Verify ordering: paragraph 1 before image 1 before paragraph 2.
	p1 := strings.Index(md, "第一段正文")
	i1 := strings.Index(md, "![配图一]")
	p2 := strings.Index(md, "第二段正文")
	if !(p1 >= 0 && i1 > p1 && p2 > i1) {
		t.Fatalf("expected inline image preserved in reading order, got:\n%s", md)
	}
}

func TestLocalizeArticleImportImagesDownloadsToVault(t *testing.T) {
	prevAllow := allowPrivateURLFetchForTest
	allowPrivateURLFetchForTest = true
	defer func() { allowPrivateURLFetchForTest = prevAllow }()

	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer ts.Close()

	vault := t.TempDir()
	origDir := settings.Get().ArticleVaultDir
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vault
		return nil
	})
	defer func() {
		_, _ = settings.Update(func(st *settings.Settings) error {
			st.ArticleVaultDir = origDir
			return nil
		})
	}()

	srv := &Server{}
	srcMD := "段落一\n\n![示例图](" + ts.URL + "/pic.png)\n\n段落二"
	outMD, total, saved := srv.localizeArticleImportImages(context.Background(), srcMD)
	if total != 1 || saved != 1 {
		t.Fatalf("expected total=1 saved=1, got total=%d saved=%d", total, saved)
	}
	if !strings.Contains(outMD, "![示例图](assets/downloads/import-") || strings.Contains(outMD, ts.URL) {
		t.Fatalf("expected localized vault relative path, got:\n%s", outMD)
	}
	// Verify file exists on disk.
	matches, _ := filepath.Glob(filepath.Join(vault, "assets", "downloads", "import-*.png"))
	if len(matches) != 1 {
		t.Fatalf("expected 1 downloaded png in vault, got %v", matches)
	}
	if b, err := os.ReadFile(matches[0]); err != nil || len(b) != len(pngBytes) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(b))
	}
}

func TestArticleVaultImportViralWritesToSelectedProjectAndDir(t *testing.T) {
	vault := t.TempDir()
	origDir := settings.Get().ArticleVaultDir
	origDirs := append([]string(nil), settings.Get().ArticleVaultDirs...)
	defer func() {
		_, _ = settings.Update(func(st *settings.Settings) error {
			st.ArticleVaultDir = origDir
			st.ArticleVaultDirs = origDirs
			return nil
		})
	}()

	srv := &Server{}
	body := `{"vaultDir":` + `"` + strings.ReplaceAll(vault, `\`, `\\`) + `"` + `,"targetDir":"公众号拆解","fileName":"测试复刻文章","title":"测试复刻文章","author":"量子位","platform":"wechat_article","sourceUrl":"https://mp.weixin.qq.com/s/demo","content":"id=\"js_content\" style=\"visibility: hidden; opacity: 0; \">\n\n第一段正文。\n\n[VIDEO:https://mmbiz.qpic.cn/cover.jpg](https://mpvideo.qpic.cn/demo.mp4)\n\n[VIDEO:外链视频](https://v.qq.com/txp/iframe/player.html?vid=x12345)","localizeImages":false}`
	req := httptest.NewRequest(http.MethodPost, "/api/article/vault/import-viral", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	raw, err := srv.articleVaultImportViral(httptest.NewRecorder(), req)
	if err != nil {
		t.Fatalf("articleVaultImportViral error: %v", err)
	}
	resMap, ok := raw.(map[string]any)
	if !ok || resMap["path"] != "公众号拆解/测试复刻文章.md" {
		t.Fatalf("unexpected response: %+v", raw)
	}
	diskBytes, err := os.ReadFile(filepath.Join(vault, "公众号拆解", "测试复刻文章.md"))
	if err != nil {
		t.Fatalf("read imported md: %v", err)
	}
	text := string(diskBytes)
	if strings.Contains(text, "js_content") || strings.Contains(text, "visibility: hidden") {
		t.Fatalf("leaked js_content attribute fragment in imported markdown:\n%s", text)
	}
	if !strings.Contains(text, "# 测试复刻文章") || !strings.Contains(text, "来源：公众号 · 作者：量子位") {
		t.Fatalf("missing header/meta in markdown content:\n%s", text)
	}
	if !strings.Contains(text, `<video src="https://mpvideo.qpic.cn/demo.mp4" poster="https://mmbiz.qpic.cn/cover.jpg" controls></video>`) {
		t.Fatalf("expected inline HTML5 <video> with poster for direct mpvideo stream, got:\n%s", text)
	}
	if !strings.Contains(text, "[🎬 查看原文视频](https://v.qq.com/txp/iframe/player.html?vid=x12345)") {
		t.Fatalf("expected fallback link for non-direct iframe video, got:\n%s", text)
	}
}
