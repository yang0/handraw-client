package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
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

func TestBuildHandrawWechatHTMLTopCoverAndNoDuplicate(t *testing.T) {
	wx := `<section style="font-size:15px;"><p>第一段正文</p><figure><img src="local://1" alt="图1"/></figure></section>`
	ph := map[string]string{
		"local://0": "/uploads/cover.png",
		"local://1": "/uploads/inline1.png",
	}
	out := buildHandrawWechatHTML(wx, "/uploads/cover.png", ph)
	coverPos := strings.Index(out, "/uploads/cover.png")
	textPos := strings.Index(out, "第一段正文")
	inlinePos := strings.Index(out, "/uploads/inline1.png")
	if coverPos < 0 || textPos < 0 || inlinePos < 0 {
		t.Fatalf("missing expected content in wechat html: %s", out)
	}
	if coverPos >= textPos {
		t.Fatalf("expected dedicated cover at top before body text, got coverPos=%d textPos=%d", coverPos, textPos)
	}

	// When cover URL is already inline, do not duplicate it.
	wxWithCover := `<section><p>开场</p><img src="local://0" alt="首图"/></section>`
	outNoDup := buildHandrawWechatHTML(wxWithCover, "/uploads/cover.png", ph)
	if cnt := strings.Count(outNoDup, "/uploads/cover.png"); cnt != 1 {
		t.Fatalf("expected inline cover once, got %d in %s", cnt, outNoDup)
	}
}

func TestBuildHandrawForumHTMLTopCoverAndInlineMarkdown(t *testing.T) {
	md := "# 标题\n\n## 第一节\n\n这是一段含 **加粗**、`代码` 和 [链接](https://handraw-style.com) 的正文。\n\n- 要点一\n- 要点二\n\n![插图](local://1)\n"
	ph := map[string]string{
		"local://0": "/uploads/cover.png",
		"local://1": "/uploads/inline1.png",
	}
	out := buildHandrawForumHTML(md, "", "/uploads/cover.png", []string{"/uploads/cover.png", "/uploads/inline1.png"}, ph)
	coverPos := strings.Index(out, "/uploads/cover.png")
	h2Pos := strings.Index(out, "<h2>第一节</h2>")
	if coverPos < 0 || h2Pos < 0 || coverPos >= h2Pos {
		t.Fatalf("expected dedicated cover before heading, got: %s", out)
	}
	if strings.Count(out, "/uploads/cover.png") != 2 { // data-media-url + img src inside single figure
		t.Fatalf("expected cover rendered once as a single figure, got: %s", out)
	}
	for _, want := range []string{"<strong>加粗</strong>", "<code>代码</code>", `href="https://handraw-style.com"`, "<ul>", "<li>要点一</li>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in fallback html, got: %s", want, out)
		}
	}
}

func TestRunDirectHandrawPublishWechatModeAnd403Fallback(t *testing.T) {
	var mu sync.Mutex
	var receivedPayloads []map[string]any
	rejectWechat := false

	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/studio/uploads":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			fn, _ := body["nameZh"].(string)
			if cat, _ := body["cat"].(string); cat != "forum" {
				t.Errorf("expected cat=forum in /api/studio/uploads, got %q", cat)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"url": "/uploads/" + fn})
		case "/api/forum/topics":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			receivedPayloads = append(receivedPayloads, body)
			should403 := rejectWechat && body["richHtmlMode"] == "wechat"
			mu.Unlock()
			if should403 {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "仅管理员或授权账号支持发布公众号 HTML 排版帖", "code": "wechat_html_forbidden"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "topicId": "topic_test_479"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeSite.Close()

	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	_ = secrets.Set(secrets.SiteToken, "tok_test_pub479")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	tmp := t.TempDir()
	coverFile := filepath.Join(tmp, "cover.png")
	inlineFile := filepath.Join(tmp, "step1.png")
	_ = os.WriteFile(coverFile, []byte("\x89PNG\r\n\x1a\ncover"), 0o644)
	_ = os.WriteFile(inlineFile, []byte("\x89PNG\r\n\x1a\nstep1"), 0o644)

	specs := []PublishMediaSpec{
		{Idx: 0, Role: "cover", Filename: "cover.png", AbsPath: coverFile, Mime: "image/png", Placeholder: "local://0"},
		{Idx: 1, Role: "inline", Filename: "step1.png", AbsPath: inlineFile, Mime: "image/png", Placeholder: "local://1"},
	}
	req := publishJobRequest{
		Title:      "测试指南",
		Markdown:   "## 步骤一\n\n![步骤一](local://1)",
		WechatHTML: `<section style="padding:12px;"><h2 style="color:#b74227;">步骤一</h2><img src="local://1"/></section>`,
		Targets:    []string{"handraw_web"},
		Overrides:  map[string]map[string]any{"handraw_web": {"category": "experience"}},
	}

	newJob := func(id string) {
		srv.Publisher.mu.Lock()
		srv.Publisher.jobs[id] = &PublishJobState{
			JobID:   id,
			Targets: []string{"handraw_web"},
			Status:  "running",
			Results: map[string]*PublishTargetResult{"handraw_web": {Platform: "handraw_web", Status: "pending"}},
		}
		srv.Publisher.mu.Unlock()
	}
	readResult := func(id string) *PublishTargetResult {
		srv.Publisher.mu.Lock()
		defer srv.Publisher.mu.Unlock()
		return srv.Publisher.jobs[id].Results["handraw_web"]
	}

	// 1. Admin / authorized account: WeChat HTML succeeds with cover at top + coverImage set.
	newJob("job-wx-1")
	srv.runDirectHandrawPublish("job-wx-1", req, specs)
	if r1 := readResult("job-wx-1"); r1.Status != "done" {
		t.Fatalf("expected wechat publish done, got %+v", r1)
	} else if !strings.Contains(r1.PostURL, "/forum/?view=topic&id=topic_test_479") {
		t.Fatalf("expected canonical forum topic url, got %q", r1.PostURL)
	}
	mu.Lock()
	p1 := receivedPayloads[0]
	mu.Unlock()
	if p1["richHtmlMode"] != "wechat" || p1["coverImage"] != "/uploads/cover.png" {
		t.Fatalf("unexpected wechat payload: %+v", p1)
	}
	body1, _ := p1["body"].(string)
	if strings.Index(body1, "/uploads/cover.png") >= strings.Index(body1, "步骤一") {
		t.Fatalf("expected cover at top of wechat body, got: %s", body1)
	}

	// 2. Non-admin account (403 on wechat): seamlessly falls back to standard HTML with cover at top.
	mu.Lock()
	receivedPayloads = nil
	rejectWechat = true
	mu.Unlock()
	newJob("job-wx-2")
	srv.runDirectHandrawPublish("job-wx-2", req, specs)
	if r2 := readResult("job-wx-2"); r2.Status != "done" {
		t.Fatalf("expected fallback publish done, got %+v", r2)
	}
	mu.Lock()
	if len(receivedPayloads) != 2 {
		t.Fatalf("expected 2 attempts (wechat 403 -> standard fallback), got %d", len(receivedPayloads))
	}
	p2 := receivedPayloads[1]
	mu.Unlock()
	if _, hasMode := p2["richHtmlMode"]; hasMode {
		t.Fatalf("fallback payload must not set richHtmlMode: %+v", p2)
	}
	body2, _ := p2["body"].(string)
	if strings.Index(body2, "/uploads/cover.png") >= strings.Index(body2, "<h2>步骤一</h2>") {
		t.Fatalf("expected cover at top of fallback body, got: %s", body2)
	}
}
