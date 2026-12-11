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
)

func TestArticleHarnessRulesContextAutoRouteAndInitAgents(t *testing.T) {
	var mu sync.Mutex
	var lastSys string
	var lastUser string
	var nextMode string // "create" | "init" | "edit"

	mockText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		lastSys = ""
		lastUser = ""
		for _, m := range req.Messages {
			role, _ := m["role"].(string)
			content, _ := m["content"].(string)
			if role == "system" {
				lastSys = content
			}
			if role == "user" {
				lastUser = content
			}
		}
		mode := nextMode
		mu.Unlock()

		var reply string
		switch mode {
		case "init":
			reply = "```markdown\n# AGENTS.md\n\n## 文风与语言习惯\n- 克制具体，避免空话。\n```"
		case "create":
			reply = `{"action":"create","suggestedPath":"公众号/咖啡手冲衍生篇.md","title":"咖啡手冲衍生篇","content":"# 咖啡手冲衍生篇\n\n结合访谈整理的全新文章。","summary":"基于 @素材 另起一篇新文章"}`
		default:
			reply = `{"title":"原文章","content":"# 原文章\n\n已按规则润色。","summary":"已润色"}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	defer mockText.Close()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "mockharness420", "name": "MockHarness420", "kind": "openai", "purpose": "text",
		"baseUrl": mockText.URL + "/v1", "apiKey": "sk-h420", "enabled": true,
		"models": []map[string]any{{"id": "h420-writer", "label": "H420 Writer"}},
	})
	if rrProv.Code != 200 {
		t.Fatalf("add provider: %d %s", rrProv.Code, rrProv.Body.String())
	}

	// Build a temporary Vault with hierarchical AGENTS.md, local .agents/skills, reference notes, and outside secret.
	parentDir := t.TempDir()
	vaultDir := filepath.Join(parentDir, "my-articles")
	_ = os.MkdirAll(filepath.Join(vaultDir, "公众号"), 0o755)
	_ = os.MkdirAll(filepath.Join(vaultDir, "素材"), 0o755)
	_ = os.MkdirAll(filepath.Join(vaultDir, ".agents", "skills", "brand-voice"), 0o755)

	_ = os.WriteFile(filepath.Join(parentDir, "escape.md"), []byte("OUTSIDE_VAULT_SECRET_NEVER_READ"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "AGENTS.md"), []byte("# 全库写作总规\nROOT_RULE_MARKER：保持短句与真实细节。"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "公众号", "AGENTS.md"), []byte("# 公众号子目录规则\nSUBDIR_RULE_MARKER：开头 100 字内给出场景钩子。"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, ".agents", "skills", "brand-voice", "SKILL.md"), []byte("---\nname: 品牌口吻\ndescription: 工作室专属文风\n---\nLOCAL_SKILL_MARKER：用第一人称冷静叙事。"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "素材", "访谈.md"), []byte("# 访谈记录\nAT_FILE_CONTEXT_MARKER：咖啡师强调水温 92 度最稳定。"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "公众号", "代表作1.md"), []byte("# 为什么手冲需要耐心\n\n"+strings.Repeat("这是一篇关于手冲咖啡与慢生活的真实代表作正文内容。", 8)), 0o644)

	rrRoot := doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vaultDir})
	if rrRoot.Code != 200 {
		t.Fatalf("set vault root failed: %d %s", rrRoot.Code, rrRoot.Body.String())
	}

	// 1. GET /api/article/vault/rules?path=公众号/草稿.md discovers root + subdir AGENTS.md & local skills.
	rrRules := doReq(t, h, srv.Token, "GET", "/api/article/vault/rules?path=%E5%85%AC%E4%BC%97%E5%8F%B7/%E8%8D%89%E7%A8%BF.md", nil)
	if rrRules.Code != 200 {
		t.Fatalf("get vault rules failed: %d %s", rrRules.Code, rrRules.Body.String())
	}
	var rulesRes articleWorkspaceRulesResult
	_ = json.Unmarshal(rrRules.Body.Bytes(), &rulesRes)
	if !rulesRes.HasRootAgents || len(rulesRes.Rules) != 2 {
		t.Fatalf("expected root + subdir AGENTS.md (2 layers), got %+v", rulesRes)
	}
	if rulesRes.Rules[0].Path != "AGENTS.md" || rulesRes.Rules[1].Path != "公众号/AGENTS.md" {
		t.Fatalf("unexpected rule order: %+v", rulesRes.Rules)
	}
	if len(rulesRes.LocalSkills) != 1 || rulesRes.LocalSkills[0].ID != "brand-voice" {
		t.Fatalf("expected vault-local skill brand-voice, got %+v", rulesRes.LocalSkills)
	}

	// 2. POST /api/article/edit in mode="auto" injects AGENTS.md + local skill + @context, blocks traversal, and routes action="create".
	mu.Lock()
	nextMode = "create"
	mu.Unlock()
	rrAuto := doReq(t, h, srv.Token, "POST", "/api/article/edit", map[string]any{
		"mode":         "auto",
		"activeFile":   "公众号/代表作1.md",
		"title":        "为什么手冲需要耐心",
		"content":      "# 为什么手冲需要耐心\n\n已有正文内容。",
		"contextPaths": []string{"素材/访谈.md", "../escape.md"},
		"skillIds":     []string{"brand-voice"},
		"instruction":  "参考 @访谈.md 另写一篇公众号衍生新文章",
		"textModelRef": "mockharness420:h420-writer",
	})
	if rrAuto.Code != 200 {
		t.Fatalf("auto mode edit failed: %d %s", rrAuto.Code, rrAuto.Body.String())
	}
	mu.Lock()
	sysSent, userSent := lastSys, lastUser
	mu.Unlock()
	if !strings.Contains(sysSent, "ROOT_RULE_MARKER") || !strings.Contains(sysSent, "SUBDIR_RULE_MARKER") {
		t.Fatalf("expected both root and subdir AGENTS.md injected into system prompt, got: %s", sysSent)
	}
	if !strings.Contains(sysSent, "LOCAL_SKILL_MARKER") {
		t.Fatalf("expected vault-local skill injected into system prompt, got: %s", sysSent)
	}
	if !strings.Contains(userSent, "AT_FILE_CONTEXT_MARKER") {
		t.Fatalf("expected @-referenced file injected into user prompt, got: %s", userSent)
	}
	if strings.Contains(userSent, "OUTSIDE_VAULT_SECRET_NEVER_READ") {
		t.Fatalf("path traversal leaked file outside vault: %s", userSent)
	}
	var autoRes struct {
		Mode          string              `json:"mode"`
		Title         string              `json:"title"`
		SuggestedPath string              `json:"suggestedPath"`
		LoadedRules   []workspaceRuleFile `json:"loadedRules"`
		UsedContext   []map[string]any    `json:"usedContext"`
	}
	_ = json.Unmarshal(rrAuto.Body.Bytes(), &autoRes)
	if autoRes.Mode != "write" || autoRes.SuggestedPath != "公众号/咖啡手冲衍生篇.md" || len(autoRes.LoadedRules) != 2 || len(autoRes.UsedContext) != 1 {
		t.Fatalf("unexpected auto create response: %+v", autoRes)
	}

	// 3. ignoreRules=true cleanly mutes AGENTS.md injection.
	mu.Lock()
	nextMode = "edit"
	mu.Unlock()
	rrMuted := doReq(t, h, srv.Token, "POST", "/api/article/edit", map[string]any{
		"mode":         "edit",
		"activeFile":   "公众号/代表作1.md",
		"ignoreRules":  true,
		"title":        "原文章",
		"content":      "# 原文章\n\n一些正文。",
		"instruction":  "润色一下",
		"textModelRef": "mockharness420:h420-writer",
	})
	if rrMuted.Code != 200 {
		t.Fatalf("muted edit failed: %d %s", rrMuted.Code, rrMuted.Body.String())
	}
	mu.Lock()
	mutedSys := lastSys
	mu.Unlock()
	if strings.Contains(mutedSys, "ROOT_RULE_MARKER") || strings.Contains(mutedSys, "SUBDIR_RULE_MARKER") {
		t.Fatalf("expected ignoreRules=true to mute AGENTS.md, got: %s", mutedSys)
	}

	// 4. POST /api/article/vault/init-agents samples representative articles & returns preview without overwriting disk.
	mu.Lock()
	nextMode = "init"
	mu.Unlock()
	rrInit := doReq(t, h, srv.Token, "POST", "/api/article/vault/init-agents", map[string]any{
		"instruction":  "偏向克制叙事风格",
		"textModelRef": "mockharness420:h420-writer",
	})
	if rrInit.Code != 200 {
		t.Fatalf("init-agents failed: %d %s", rrInit.Code, rrInit.Body.String())
	}
	var initRes struct {
		Path         string   `json:"path"`
		Content      string   `json:"content"`
		Exists       bool     `json:"exists"`
		SampledFiles []string `json:"sampledFiles"`
	}
	_ = json.Unmarshal(rrInit.Body.Bytes(), &initRes)
	if initRes.Path != "AGENTS.md" || !initRes.Exists || len(initRes.SampledFiles) == 0 || strings.HasPrefix(initRes.Content, "```") {
		t.Fatalf("unexpected init-agents response: %+v", initRes)
	}
	// Disk AGENTS.md must remain untouched until user explicitly confirms save.
	onDisk, _ := os.ReadFile(filepath.Join(vaultDir, "AGENTS.md"))
	if !strings.Contains(string(onDisk), "ROOT_RULE_MARKER") {
		t.Fatalf("init-agents unexpectedly overwrote existing AGENTS.md on disk")
	}

	// 5. Fallback to CLAUDE.md when root AGENTS.md is absent.
	claudeVault := filepath.Join(parentDir, "claude-vault")
	_ = os.MkdirAll(claudeVault, 0o755)
	_ = os.WriteFile(filepath.Join(claudeVault, "CLAUDE.md"), []byte("CLAUDE_FALLBACK_RULE"), 0o644)
	claudeRules := discoverArticleWorkspaceRules(claudeVault, "")
	if claudeRules.HasRootAgents || len(claudeRules.Rules) != 1 || claudeRules.Rules[0].Path != "CLAUDE.md" {
		t.Fatalf("expected CLAUDE.md fallback, got %+v", claudeRules)
	}
}

func TestArticleWriteSanitizesHallucinatedImages(t *testing.T) {
	vaultDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(vaultDir, "assets"), 0o755)
	_ = os.WriteFile(filepath.Join(vaultDir, "assets", "real-shot.png"), []byte("png"), 0o644)

	ctxRefs := []workspaceContextRef{
		{Path: "素材/参考.md", Kind: "file", Content: "真实引用图：https://cdn.example.com/real-from-ref.png"},
	}
	draft := strings.Join([]string{
		"# 教程",
		"",
		"![手绘图注桌面悬浮球](assets/fake-ball.png)",
		"",
		"![[不存在的图.png]]",
		"",
		"![占位网络图](https://example.com/hallucinated.png)",
		"",
		"![真实本地图](assets/real-shot.png)",
		"",
		"![真实参考图](https://cdn.example.com/real-from-ref.png)",
		"",
		"```markdown",
		"![代码块示例](assets/example-only.png)",
		"```",
	}, "\n")

	out := sanitizeHallucinatedImages(draft, vaultDir, "公众号/教程.md", "", "", ctxRefs)
	if strings.Contains(out, "fake-ball.png") || !strings.Contains(out, "> 📷 建议配图：手绘图注桌面悬浮球") {
		t.Fatalf("expected hallucinated local image downgraded to cue, got:\n%s", out)
	}
	if strings.Contains(out, "![[不存在的图.png]]") || !strings.Contains(out, "> 📷 建议配图：不存在的图") {
		t.Fatalf("expected hallucinated wikilink image downgraded to cue, got:\n%s", out)
	}
	if strings.Contains(out, "hallucinated.png") || !strings.Contains(out, "> 📷 建议配图：占位网络图") {
		t.Fatalf("expected hallucinated remote URL downgraded to cue, got:\n%s", out)
	}
	if !strings.Contains(out, "![真实本地图](assets/real-shot.png)") {
		t.Fatalf("expected real vault image preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "![真实参考图](https://cdn.example.com/real-from-ref.png)") {
		t.Fatalf("expected image URL from @context preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "![代码块示例](assets/example-only.png)") {
		t.Fatalf("expected fenced code block left untouched, got:\n%s", out)
	}
}

func TestArticleWritePreservesSuggestedPathURLEncodedAndVaultAbsImages(t *testing.T) {
	vaultDir := t.TempDir()
	draftDir := filepath.Join(vaultDir, "x-articles", "2026-12", "10-xhs-tuwen")
	assetsDir := filepath.Join(draftDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	_ = os.WriteFile(filepath.Join(assetsDir, "01.png"), []byte("png1"), 0o644)
	_ = os.WriteFile(filepath.Join(assetsDir, "02_小红书.png"), []byte("png2"), 0o644)
	absImg3 := filepath.Join(assetsDir, "03.png")
	_ = os.WriteFile(absImg3, []byte("png3"), 0o644)

	extraDir := filepath.Join(vaultDir, "downloads")
	_ = os.MkdirAll(extraDir, 0o755)
	_ = os.WriteFile(filepath.Join(extraDir, "04.png"), []byte("png4"), 0o644)

	draft := strings.Join([]string{
		"# 小红书图文教程",
		"",
		"![步骤一](assets/01.png)",
		"",
		"![步骤二](assets/02_%E5%B0%8F%E7%BA%A2%E4%B9%A6.png)",
		"",
		"![步骤三](" + absImg3 + ")",
		"",
		"![步骤四](04.png)",
		"",
		"![幻觉图](assets/not-found.png)",
	}, "\n")

	out, resolved := sanitizeHallucinatedImagesWithMeta(
		draft,
		vaultDir,
		"x-articles/小红书.md",
		"x-articles/2026-12/10-xhs-tuwen/article.md",
		"",
		"写一篇教程",
		nil,
		[]string{"downloads/04.png"},
	)

	if !strings.Contains(out, "![步骤一](assets/01.png)") {
		t.Fatalf("expected suggestedPath asset 01.png preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "![步骤二](assets/02_%E5%B0%8F%E7%BA%A2%E4%B9%A6.png)") {
		t.Fatalf("expected URL-encoded Chinese asset preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "![步骤三](assets/03.png)") {
		t.Fatalf("expected vault-internal absolute path normalized to assets/03.png, got:\n%s", out)
	}
	if !strings.Contains(out, "![步骤四](04.png)") {
		t.Fatalf("expected tool-saved extraFile asset preserved, got:\n%s", out)
	}
	if strings.Contains(out, "not-found.png") || !strings.Contains(out, "> 📷 建议配图：幻觉图") {
		t.Fatalf("expected missing image still downgraded to cue, got:\n%s", out)
	}
	if got := resolved["assets/01.png"]; got != "x-articles/2026-12/10-xhs-tuwen/assets/01.png" {
		t.Fatalf("expected resolvedImages[assets/01.png]=x-articles/2026-12/10-xhs-tuwen/assets/01.png, got %q (all=%v)", got, resolved)
	}
	if got := resolved["assets/03.png"]; got != "x-articles/2026-12/10-xhs-tuwen/assets/03.png" {
		t.Fatalf("expected resolvedImages[assets/03.png] populated, got %q", got)
	}
	if got := resolved["04.png"]; got != "downloads/04.png" {
		t.Fatalf("expected resolvedImages[04.png]=downloads/04.png, got %q", got)
	}
}

func TestArticleHarnessExternalResearchWeChatXAndDownload(t *testing.T) {
	prevAllow := allowPrivateURLFetchForTest
	allowPrivateURLFetchForTest = true
	t.Cleanup(func() { allowPrivateURLFetchForTest = prevAllow })

	// 1. Mock external web/image/search server.
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15c4\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82")
	var extBase string
	mockExt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/search"):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><body>
				<a class="result__a" href="` + extBase + `/wx-article">公众号深度评测：手绘效率工具</a>
				<a class="result__snippet">详细介绍了矢量标注与无限画布工作流。</a>
			</body></html>`))
		case r.URL.Path == "/wx-article":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><head><title>公众号测试</title></head><body>
				<h1 id="activity-name">手绘图注实战评测</h1>
				<a id="js_name">手绘风实验室</a>
				<div id="js_content">
					<p>第一段：手绘图注可以把网页截图与矢量标注合二为一。</p>
					<img data-src="` + extBase + `/media/demo.png?wx_fmt=png" />
				</div>
			</body></html>`))
		case r.URL.Path == "/media/demo.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockExt.Close()
	extBase = mockExt.URL

	prevSearch := searchEndpointOverrideForTest
	searchEndpointOverrideForTest = extBase + "/search"
	t.Cleanup(func() { searchEndpointOverrideForTest = prevSearch })

	// 2. Verify wechatMPAdapter unit extraction directly.
	wxURL := extBase + "/wx-article"
	uParsed, _ := url.Parse(wxURL)
	if !(wechatMPAdapter{}).Match(&url.URL{Host: "mp.weixin.qq.com"}) {
		t.Fatalf("expected wechatMPAdapter to match mp.weixin.qq.com")
	}
	wxEx, err := (wechatMPAdapter{}).Extract(t.Context(), wxURL, uParsed)
	if err != nil {
		t.Fatalf("wechatMPAdapter extract failed: %v", err)
	}
	if wxEx.Platform != "wechat" || wxEx.Title != "手绘图注实战评测" || wxEx.Author != "手绘风实验室" ||
		!strings.Contains(wxEx.Text, "矢量标注合二为一") || len(wxEx.Images) != 1 || !strings.Contains(wxEx.Images[0], "/media/demo.png") {
		t.Fatalf("unexpected wechatMPAdapter output: %+v", wxEx)
	}

	// 3. End-to-end tool loop in POST /api/article/edit: web_search -> fetch_url + download_file -> final article.
	var turn int
	var mu sync.Mutex
	mockText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		turn++
		curTurn := turn
		lastMsg, _ := req.Messages[len(req.Messages)-1]["content"].(string)
		mu.Unlock()

		var reply string
		switch curTurn {
		case 1:
			reply = `{"tool":"web_search","query":"手绘图注 效率工具"}`
		case 2:
			if !strings.Contains(lastMsg, "公众号深度评测") {
				t.Fatalf("expected web_search results in turn 2, got: %s", lastMsg)
			}
			reply = `{"toolCalls":[{"tool":"fetch_url","url":"` + extBase + `/wx-article"},{"tool":"download_file","url":"` + extBase + `/media/demo.png","saveAs":"assets/downloads/wx-demo.png"}]}`
		default:
			if !strings.Contains(lastMsg, "手绘图注实战评测") || !strings.Contains(lastMsg, "assets/downloads/wx-demo.png") {
				t.Fatalf("expected fetch_url and download_file results in turn 3, got: %s", lastMsg)
			}
			reply = `{"title":"手绘图注实战指南","content":"# 手绘图注实战指南\n\n结合外部实测资料，来看看实际效果：\n\n![实测截图](assets/downloads/wx-demo.png)","summary":"已完成检索外部资料并下载配图成稿"}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	defer mockText.Close()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	vaultDir := t.TempDir()
	_ = doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vaultDir})
	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "mockext423", "name": "MockExt423", "kind": "openai", "purpose": "text",
		"baseUrl": mockText.URL + "/v1", "apiKey": "sk-ext423", "enabled": true,
		"models": []map[string]any{{"id": "ext-writer", "label": "Ext Writer"}},
	})
	if rrProv.Code != 200 {
		t.Fatalf("add provider: %d %s", rrProv.Code, rrProv.Body.String())
	}

	rr := doReq(t, h, srv.Token, "POST", "/api/article/edit", map[string]any{
		"mode":         "write",
		"instruction":  "帮我搜一下手绘图注的评测资料，下载配图并写一篇新文章",
		"textModelRef": "mockext423:ext-writer",
	})
	if rr.Code != 200 {
		t.Fatalf("article edit with research loop failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Mode            string                  `json:"mode"`
		Content         string                  `json:"content"`
		ResearchSteps   []harnessResearchStep   `json:"researchSteps"`
		DownloadedFiles []harnessDownloadedFile `json:"downloadedFiles"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if out.Mode != "write" || !strings.Contains(out.Content, "![实测截图](assets/downloads/wx-demo.png)") {
		t.Fatalf("expected final article to preserve real downloaded image, got: %+v", out)
	}
	if len(out.ResearchSteps) != 3 || len(out.DownloadedFiles) != 1 || out.DownloadedFiles[0].Path != "assets/downloads/wx-demo.png" {
		t.Fatalf("unexpected researchSteps/downloadedFiles: steps=%+v downloads=%+v", out.ResearchSteps, out.DownloadedFiles)
	}
	diskData, rErr := os.ReadFile(filepath.Join(vaultDir, "assets", "downloads", "wx-demo.png"))
	if rErr != nil || len(diskData) != len(pngBytes) {
		t.Fatalf("expected downloaded PNG on disk, err=%v len=%d", rErr, len(diskData))
	}
}

func TestArticleWriteAndAutoIncludeHumanWritingBaseline(t *testing.T) {
	var mu sync.Mutex
	var capturedSys []string
	mockText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		for _, m := range req.Messages {
			if m["role"] == "system" {
				s, _ := m["content"].(string)
				capturedSys = append(capturedSys, s)
			}
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"title":"手冲的讲究","content":"# 手冲的讲究\n\n水烧到 92 度时先闷蒸三十秒。","summary":"直出"}`}}},
		})
	}))
	defer mockText.Close()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	_ = doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "mocktone424", "name": "MockTone424", "kind": "openai", "purpose": "text",
		"baseUrl": mockText.URL + "/v1", "apiKey": "sk-tone", "enabled": true,
		"models": []map[string]any{{"id": "tone-writer", "label": "Tone Writer"}},
	})

	for _, mode := range []string{"write", "auto"} {
		rr := doReq(t, h, srv.Token, "POST", "/api/article/edit", map[string]any{
			"mode":         mode,
			"title":        "手冲测试",
			"content":      "# 手冲测试\n\n已有正文。",
			"instruction":  "帮我写一篇手冲咖啡经验",
			"textModelRef": "mocktone424:tone-writer",
		})
		if rr.Code != 200 {
			t.Fatalf("mode %s failed: %d %s", mode, rr.Code, rr.Body.String())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(capturedSys) != 2 {
		t.Fatalf("expected 2 captured system prompts, got %d", len(capturedSys))
	}
	for i, s := range capturedSys {
		if !strings.Contains(s, "真人直出写作铁律") || !strings.Contains(s, "反 PPT 列表体") {
			t.Fatalf("prompt %d missing humanWritingBaseline: %s", i, s)
		}
	}
}
