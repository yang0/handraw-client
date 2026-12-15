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
