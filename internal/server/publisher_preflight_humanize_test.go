package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtectAndRestoreMarkdownTokens(t *testing.T) {
	src := "# 标题\n\n第一段文字\n\n![封面图](local://0)\n\n```go\nfmt.Println(\"hi\")\n```\n\n![[附图.png]]\n\n结尾。"
	protected, tokens := protectMarkdownTokens(src)
	if len(tokens) != 3 {
		t.Fatalf("expected 3 protected tokens, got %d", len(tokens))
	}
	if strings.Contains(protected, "local://0") || strings.Contains(protected, "fmt.Println") || strings.Contains(protected, "附图.png") {
		t.Fatalf("expected all images and code fences to be masked, got: %s", protected)
	}
	restored, missing := restoreMarkdownTokens(strings.ReplaceAll(protected, "第一段文字", "润色后的第一段"), tokens)
	if missing != 0 {
		t.Fatalf("expected 0 missing tokens, got %d", missing)
	}
	if !strings.Contains(restored, "![封面图](local://0)") || !strings.Contains(restored, "fmt.Println") || !strings.Contains(restored, "![[附图.png]]") {
		t.Fatalf("restored markdown lost protected tokens: %s", restored)
	}
}

func TestPublisherPreflightRules(t *testing.T) {
	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "sample.png")
	if err := os.WriteFile(imgPath, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Server{}

	// 1. WeChat newspic without images must fail with blocking error.
	body1, _ := json.Marshal(map[string]any{
		"title":   "测试小绿书",
		"targets": []string{"weixin"},
		"overrides": map[string]any{
			"weixin": map[string]any{"articleType": "newspic"},
		},
	})
	req1 := httptest.NewRequest(http.MethodPost, "/api/publisher/preflight", bytes.NewReader(body1))
	res1, err := s.publisherPreflight(httptest.NewRecorder(), req1)
	if err != nil {
		t.Fatalf("preflight error: %v", err)
	}
	m1 := res1.(map[string]any)
	if m1["canSubmit"].(bool) {
		t.Fatalf("expected newspic without images to block submission: %+v", m1)
	}

	// 2. Valid image + newspic + XHS should pass canSubmit=true, warning only if title > 20 runes for XHS.
	body2, _ := json.Marshal(map[string]any{
		"title":     "这是一个超过二十个字的小红书标题测试用来验证黄灯提醒是否触发",
		"plainText": "简短的正文内容",
		"targets":   []string{"weixin", "xiaohongshu"},
		"media": []map[string]any{
			{"path": imgPath, "role": "cover", "filename": "sample.png"},
		},
		"overrides": map[string]any{
			"weixin": map[string]any{"articleType": "newspic"},
		},
	})
	req2 := httptest.NewRequest(http.MethodPost, "/api/publisher/preflight", bytes.NewReader(body2))
	res2, err := s.publisherPreflight(httptest.NewRecorder(), req2)
	if err != nil {
		t.Fatalf("preflight error: %v", err)
	}
	m2 := res2.(map[string]any)
	if !m2["canSubmit"].(bool) {
		t.Fatalf("expected valid media to allow submission: %+v", m2)
	}
	if m2["warnCount"].(int) == 0 {
		t.Fatalf("expected XHS long title warning: %+v", m2)
	}
}

func TestPublisherPreflightWeixinNewspicRules(t *testing.T) {
	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "card.png")
	if err := os.WriteFile(imgPath, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{}

	runPreflight := func(payload map[string]any) (bool, int, int, map[string]publishPreflightCheck) {
		t.Helper()
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/publisher/preflight", bytes.NewReader(b))
		res, err := s.publisherPreflight(httptest.NewRecorder(), req)
		if err != nil {
			t.Fatalf("preflight error: %v", err)
		}
		m := res.(map[string]any)
		checks := m["checks"].([]publishPreflightCheck)
		byCode := make(map[string]publishPreflightCheck, len(checks))
		for _, c := range checks {
			byCode[c.Code] = c
		}
		return m["canSubmit"].(bool), m["errorCount"].(int), m["warnCount"].(int), byCode
	}

	// 1. 0 images -> blocking error (wx_newspic_no_img).
	canSubmit, errCount, _, byCode := runPreflight(map[string]any{
		"title":     "贴图无图拦截",
		"plainText": "正文内容",
		"targets":   []string{"weixin"},
		"overrides": map[string]any{"weixin": map[string]any{"articleType": "newspic"}},
	})
	if canSubmit || errCount == 0 || byCode["wx_newspic_no_img"].Level != "error" {
		t.Fatalf("expected wx_newspic_no_img error, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}

	// 2. >20-char title -> warn (wx_title_long), and >120-char summary must NOT trigger wx_digest_long in newspic mode.
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     strings.Repeat("标", 25),
		"summary":   strings.Repeat("摘", 150),
		"plainText": "简短贴图文案",
		"targets":   []string{"weixin"},
		"media":     []map[string]any{{"path": imgPath, "role": "slide", "filename": "card.png"}},
		"overrides": map[string]any{"weixin": map[string]any{"articleType": "newspic"}},
	})
	if !canSubmit || errCount != 0 {
		t.Fatalf("expected canSubmit=true, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}
	if byCode["wx_title_long"].Level != "warn" {
		t.Fatalf("expected wx_title_long warn for >20 rune newspic title, got %+v", byCode)
	}
	if _, hasDigest := byCode["wx_digest_long"]; hasDigest {
		t.Fatalf("newspic mode must skip 120-char digest check, got %+v", byCode)
	}

	// 3. >20 images -> warn (wx_newspic_img_limit).
	media21 := make([]map[string]any, 21)
	for i := range media21 {
		media21[i] = map[string]any{"path": imgPath, "role": "slide", "filename": "card.png"}
	}
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "二十一张贴图测试",
		"plainText": "正文",
		"targets":   []string{"weixin"},
		"media":     media21,
		"overrides": map[string]any{"weixin": map[string]any{"articleType": "newspic"}},
	})
	if !canSubmit || errCount != 0 || byCode["wx_newspic_img_limit"].Level != "warn" {
		t.Fatalf("expected wx_newspic_img_limit warn, got canSubmit=%v checks=%+v", canSubmit, byCode)
	}

	// 4. >1000-char cleaned body -> warn (wx_newspic_text_long); markdown syntax stripped before counting.
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "超长正文贴图测试",
		"plainText": strings.Repeat("文", 1005),
		"targets":   []string{"weixin"},
		"media":     []map[string]any{{"path": imgPath, "role": "slide", "filename": "card.png"}},
		"overrides": map[string]any{"weixin": map[string]any{"articleType": "newspic"}},
	})
	if !canSubmit || errCount != 0 || byCode["wx_newspic_text_long"].Level != "warn" {
		t.Fatalf("expected wx_newspic_text_long warn, got canSubmit=%v checks=%+v", canSubmit, byCode)
	}

	// Markdown-heavy body > 1000 raw runes but <= 1000 cleaned runes should NOT warn.
	mdBody := "## 标题\n\n```js\n" + strings.Repeat("console.log('ignored');\n", 20) + "```\n\n" +
		"**" + strings.Repeat("字", 200) + "** [链接文字](https://example.com/" + strings.Repeat("a", 400) + ") `code`"
	canSubmit, errCount, warnCount, byCode := runPreflight(map[string]any{
		"title":     "正常贴图标题",
		"markdown":  mdBody,
		"targets":   []string{"weixin"},
		"media":     []map[string]any{{"path": imgPath, "role": "slide", "filename": "card.png"}},
		"overrides": map[string]any{"weixin": map[string]any{"articleType": "newspic"}},
	})
	if !canSubmit || errCount != 0 || warnCount != 0 {
		t.Fatalf("expected valid markdown-stripped newspic with 0 errors and 0 warnings, got canSubmit=%v err=%d warn=%d checks=%+v", canSubmit, errCount, warnCount, byCode)
	}

	// 5. Normal news mode still uses 64-rune title & 120-rune digest limits.
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     strings.Repeat("长", 30),
		"summary":   strings.Repeat("摘", 130),
		"plainText": "长图文正文",
		"targets":   []string{"weixin"},
		"media":     []map[string]any{{"path": imgPath, "role": "cover", "filename": "card.png"}},
		"overrides": map[string]any{"weixin": map[string]any{"articleType": "news"}},
	})
	if !canSubmit || errCount != 0 {
		t.Fatalf("expected news mode canSubmit=true, got %+v", byCode)
	}
	if _, hasTitleWarn := byCode["wx_title_long"]; hasTitleWarn {
		t.Fatalf("30-rune news title must not trigger wx_title_long: %+v", byCode)
	}
	if byCode["wx_digest_long"].Level != "warn" {
		t.Fatalf("expected news mode >120-rune summary to trigger wx_digest_long: %+v", byCode)
	}
}

func TestPublisherPreflightDouyinRules(t *testing.T) {
	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "slide.png")
	if err := os.WriteFile(imgPath, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, 0o600); err != nil {
		t.Fatal(err)
	}
	gifPath := filepath.Join(tmp, "anim.gif")
	if err := os.WriteFile(gifPath, []byte("GIF89a"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{}

	runPreflight := func(payload map[string]any) (bool, int, int, map[string]publishPreflightCheck) {
		t.Helper()
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/publisher/preflight", bytes.NewReader(b))
		res, err := s.publisherPreflight(httptest.NewRecorder(), req)
		if err != nil {
			t.Fatalf("preflight error: %v", err)
		}
		m := res.(map[string]any)
		checks := m["checks"].([]publishPreflightCheck)
		byCode := make(map[string]publishPreflightCheck, len(checks))
		for _, c := range checks {
			byCode[c.Code] = c
		}
		return m["canSubmit"].(bool), m["errorCount"].(int), m["warnCount"].(int), byCode
	}

	// 1. 0 images -> blocking error (dy_no_img).
	canSubmit, errCount, _, byCode := runPreflight(map[string]any{
		"title":     "抖音无图拦截",
		"plainText": "正文内容",
		"targets":   []string{"douyin"},
	})
	if canSubmit || errCount == 0 || byCode["dy_no_img"].Level != "error" || byCode["dy_no_img"].Platform != "douyin" {
		t.Fatalf("expected dy_no_img error, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}

	// 2. >35 images -> warn (dy_img_limit).
	media36 := make([]map[string]any, 36)
	for i := range media36 {
		media36[i] = map[string]any{"path": imgPath, "role": "slide", "filename": "slide.png"}
	}
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "三十六张图测试",
		"plainText": "正文",
		"targets":   []string{"douyin"},
		"media":     media36,
	})
	if !canSubmit || errCount != 0 || byCode["dy_img_limit"].Level != "warn" {
		t.Fatalf("expected dy_img_limit warn, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}

	// 3a. ALL-GIF media -> blocking error (dy_gif_unsupported, canSubmit=false, matching douyin.js).
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "全动图拦截测试",
		"plainText": "正文",
		"targets":   []string{"douyin"},
		"media":     []map[string]any{{"path": gifPath, "role": "slide", "filename": "anim.gif"}},
	})
	if canSubmit || errCount == 0 || byCode["dy_gif_unsupported"].Level != "error" {
		t.Fatalf("expected all-GIF dy_gif_unsupported error, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}

	// 3b. Mixed GIF + static image -> warn only (dy_gif_unsupported, canSubmit=true).
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "混合动图警告测试",
		"plainText": "正文",
		"targets":   []string{"douyin"},
		"media": []map[string]any{
			{"path": imgPath, "role": "slide", "filename": "slide.png"},
			{"path": gifPath, "role": "slide", "filename": "anim.gif"},
		},
	})
	if !canSubmit || errCount != 0 || byCode["dy_gif_unsupported"].Level != "warn" {
		t.Fatalf("expected mixed-GIF dy_gif_unsupported warn, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}

	// 3c. GIF detected via /files/img?path=...&from=... resolved path and via m.Filename.
	urlGifPath := "/files/img?path=" + url.QueryEscape(gifPath) + "&from=test.md"
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "URL路径动图拦截测试",
		"plainText": "正文",
		"targets":   []string{"douyin"},
		"media":     []map[string]any{{"path": urlGifPath, "role": "slide", "filename": "cover"}},
	})
	if canSubmit || errCount == 0 || byCode["dy_gif_unsupported"].Level != "error" {
		t.Fatalf("expected URL-wrapped GIF dy_gif_unsupported error, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "文件名动图拦截测试",
		"plainText": "正文",
		"targets":   []string{"douyin"},
		"media":     []map[string]any{{"path": imgPath, "role": "slide", "filename": "override.gif"}},
	})
	if canSubmit || errCount == 0 || byCode["dy_gif_unsupported"].Level != "error" {
		t.Fatalf("expected filename GIF dy_gif_unsupported error, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}

	// 4. Title >20 runes (via override) -> warn (dy_title_long).
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "短标题",
		"plainText": "正文",
		"targets":   []string{"douyin"},
		"media":     []map[string]any{{"path": imgPath, "role": "slide", "filename": "slide.png"}},
		"overrides": map[string]any{"douyin": map[string]any{"title": strings.Repeat("标", 21)}},
	})
	if !canSubmit || errCount != 0 || byCode["dy_title_long"].Level != "warn" {
		t.Fatalf("expected dy_title_long warn, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}

	// 5. Body >1000 cleaned runes -> warn (dy_body_long).
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "超长正文测试",
		"plainText": strings.Repeat("文", 1001),
		"targets":   []string{"douyin"},
		"media":     []map[string]any{{"path": imgPath, "role": "slide", "filename": "slide.png"}},
	})
	if !canSubmit || errCount != 0 || byCode["dy_body_long"].Level != "warn" {
		t.Fatalf("expected dy_body_long warn, got canSubmit=%v errCount=%d checks=%+v", canSubmit, errCount, byCode)
	}

	// 6. Markdown-heavy body >1000 raw runes but <=1000 cleaned runes should NOT warn.
	mdBody := "## 标题\n\n```js\n" + strings.Repeat("console.log('ignored');\n", 20) + "```\n\n" +
		"**" + strings.Repeat("字", 200) + "** [链接文字](https://example.com/" + strings.Repeat("a", 400) + ") `code`"
	canSubmit, errCount, warnCount, byCode := runPreflight(map[string]any{
		"title":    strings.Repeat("标", 20),
		"markdown": mdBody,
		"targets":  []string{"douyin"},
		"media":    []map[string]any{{"path": imgPath, "role": "slide", "filename": "slide.png"}},
	})
	if !canSubmit || errCount != 0 || warnCount != 0 {
		t.Fatalf("expected valid douyin payload with 0 errors and 0 warnings, got canSubmit=%v err=%d warn=%d checks=%+v", canSubmit, errCount, warnCount, byCode)
	}

	// 7. Body <=1000 alone, but appended #tags push effective length >1000 -> warn (dy_body_long).
	canSubmit, errCount, _, byCode = runPreflight(map[string]any{
		"title":     "话题超长测试",
		"plainText": strings.Repeat("字", 990),
		"tags":      []string{"手绘风格", "插画教程", "灵感日常"},
		"targets":   []string{"douyin"},
		"media":     []map[string]any{{"path": imgPath, "role": "slide", "filename": "slide.png"}},
	})
	if !canSubmit || errCount != 0 || byCode["dy_body_long"].Level != "warn" {
		t.Fatalf("expected tags+body >1000 to trigger dy_body_long warn, got canSubmit=%v err=%d checks=%+v", canSubmit, errCount, byCode)
	}
}
