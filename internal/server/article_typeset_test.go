package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
)

func TestArticleTypesetDesignAndSkillInjection(t *testing.T) {
	var capturedSystem string
	var capturedUser string

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range req.Messages {
			if m.Role == "system" {
				capturedSystem = m.Content
			} else if m.Role == "user" {
				capturedUser = m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"theme":{"name":"杂志深蓝","desc":"专业科技杂志风","accent":"#2563EB","bg":"#ffffff","text":"#1e293b","muted":"#64748b","quoteBg":"#eff6ff","tableHeadBg":"#dbeafe","border":"#bfdbfe","codeBg":"#0f172a","codeText":"#e2e8f0","headingStyle":"pill","fontSize":16,"lineHeight":1.8,"imgRadius":12,"imgShadow":true,"showCaption":true,"linkMode":"accent"},"summary":"根据科技干货调性与排版 Skill 生成"}`,
					},
				},
			},
		})
	}))
	defer llmSrv.Close()

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()

	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = []settings.Provider{{
			ID: "p_ts", Name: "TestLLM", Kind: "openai", Purpose: "text", BaseURL: llmSrv.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "gpt-4o-mini", Label: "Test"}},
		}}
		return nil
	})

	// Install a custom inline typesetting skill first.
	h := srv.Handler()
	skRes := doReq(t, h, srv.Token, http.MethodPost, "/api/skills/install", map[string]any{
		"id":          "my-wechat-typeset",
		"name":        "我的公众号排版规范",
		"description": "克制科技蓝杂志风格",
		"content":     "# 我的公众号排版规范\n- 主色使用科技蓝 #2563eb\n- 二级标题用胶囊徽章",
	})
	if skRes.Code != http.StatusOK {
		t.Fatalf("install custom skill failed: %d %s", skRes.Code, skRes.Body.String())
	}

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/article/typeset", map[string]any{
		"title":        "AI Agent 工作流实战指南",
		"content":      "## 核心架构\n\n这是一个长文测试段落。",
		"mode":         "design",
		"skillIds":     []string{"my-wechat-typeset"},
		"textModelRef": "p_ts:gpt-4o-mini",
		"instruction":  "适合手机端深度阅读",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("articleTypeset design failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK         bool                    `json:"ok"`
		Mode       string                  `json:"mode"`
		Theme      articleTypesetThemeSpec `json:"theme"`
		Summary    string                  `json:"summary"`
		UsedSkills []map[string]string     `json:"usedSkills"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	if !resp.OK || resp.Mode != "design" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
	if resp.Theme.Accent != "#2563eb" || resp.Theme.HeadingStyle != "pill" || resp.Theme.FontSize != 16 {
		t.Fatalf("unexpected theme spec: %+v", resp.Theme)
	}
	if len(resp.UsedSkills) != 1 || resp.UsedSkills[0]["id"] != "my-wechat-typeset" {
		t.Fatalf("expected custom skill recorded in usedSkills, got %+v", resp.UsedSkills)
	}
	if !strings.Contains(capturedSystem, "我的公众号排版规范") && !strings.Contains(capturedUser, "我的公众号排版规范") {
		t.Fatalf("expected custom skill prompt to be injected into LLM request")
	}
}

func TestArticleTypesetHTMLSanitizesAndTracksMissingImageTokens(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"themeName":"暖纸专栏","summary":"保留图 0，提示缺失图 1","html":"<section style=\"padding:16px;\"><script>alert(1)</script><p onclick=\"evil()\">正文</p><img src=\"{{IMG_0}}\" style=\"max-width:100%;\" /></section>"}`,
					},
				},
			},
		})
	}))
	defer llmSrv.Close()

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()

	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = []settings.Provider{{
			ID: "p_ts2", Name: "TestLLM2", Kind: "openai", Purpose: "text", BaseURL: llmSrv.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "gpt-4o-mini", Label: "Test2"}},
		}}
		return nil
	})

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/article/typeset", map[string]any{
		"title":        "配图测试",
		"content":      "正文\n\n![图0]({{IMG_0}})\n\n![图1]({{IMG_1}})",
		"mode":         "html",
		"textModelRef": "p_ts2:gpt-4o-mini",
		"imageTokens":  []string{"{{IMG_0}}", "{{IMG_1}}"},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("articleTypeset html failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK                 bool     `json:"ok"`
		HTML               string   `json:"html"`
		MissingImageTokens []string `json:"missingImageTokens"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	if strings.Contains(strings.ToLower(resp.HTML), "<script") || strings.Contains(strings.ToLower(resp.HTML), "onclick") {
		t.Fatalf("expected script and inline event handlers stripped, got: %s", resp.HTML)
	}
	if !strings.Contains(resp.HTML, "{{IMG_0}}") {
		t.Fatalf("expected {{IMG_0}} preserved in html: %s", resp.HTML)
	}
	if len(resp.MissingImageTokens) != 1 || resp.MissingImageTokens[0] != "{{IMG_1}}" {
		t.Fatalf("expected missingImageTokens=[{{IMG_1}}], got %+v", resp.MissingImageTokens)
	}
	if count := strings.Count(resp.HTML, handrawTypesetCreditText); count != 1 {
		t.Fatalf("expected 1 typeset credit line, got %d in: %s", count, resp.HTML)
	}
}

func TestNormalizeThemeTokensInHTMLPreservesWhiteTextAndTokenizesPalette(t *testing.T) {
	in := `<section style="background:#ffffff;color:#2c2825;"><h2 style="border-left:4px solid #c84b31;"><span style="background:#c84b31;color:#ffffff;">标题</span></h2><blockquote style="background-color:#f9f4ec;border:1px solid #e6ddd0;">引用</blockquote></section>`
	got := normalizeThemeTokensInHTML(in, map[string]any{
		"accent":  "#c84b31",
		"bg":      "#ffffff",
		"text":    "#2c2825",
		"quoteBg": "#f9f4ec",
		"border":  "#e6ddd0",
	})
	for _, want := range []string{
		"background:{{BG}}",
		"color:{{TEXT}}",
		"border-left:4px solid {{ACCENT}}",
		"background:{{ACCENT}};color:#ffffff",
		"background-color:{{QUOTE_BG}}",
		"border:1px solid {{BORDER}}",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in tokenized html:\n%s", want, got)
		}
	}
}

func TestArticleTypesetExtractSkill(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"name":"暖纸编号杂志风","description":"编号胶囊二级标题 + 柔和金句卡片","skillContent":"# 暖纸编号杂志风\n\n## 标题规范\n- 二级标题使用 {{ACCENT}} 编号徽章"}`,
					},
				},
			},
		})
	}))
	defer llmSrv.Close()

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()

	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = []settings.Provider{{
			ID: "p_ts3", Name: "TestLLM3", Kind: "openai", Purpose: "text", BaseURL: llmSrv.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "gpt-4o-mini", Label: "Test3"}},
		}}
		return nil
	})

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/article/typeset", map[string]any{
		"title":        "杂志编号风",
		"content":      `<section style="background:{{BG}};color:{{TEXT}};"><h2 style="border-left:4px solid {{ACCENT}};">01 引言</h2></section>`,
		"mode":         "extract_skill",
		"instruction":  "杂志专栏感",
		"textModelRef": "p_ts3:gpt-4o-mini",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("articleTypeset extract_skill failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK           bool   `json:"ok"`
		Mode         string `json:"mode"`
		Name         string `json:"name"`
		Description  string `json:"description"`
		SkillContent string `json:"skillContent"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	if !resp.OK || resp.Mode != "extract_skill" || resp.Name != "暖纸编号杂志风" || !strings.Contains(resp.SkillContent, "{{ACCENT}}") {
		t.Fatalf("unexpected extract_skill resp: %+v", resp)
	}
}

func TestArticleTypesetSyncHTMLMode(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	var lastUser string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 0 {
			lastUser = req.Messages[len(req.Messages)-1].Content
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": `{"themeName":"杂志编号版式","summary":"已保留原版式结构并同步更新第二段文字","html":"<section style=\"background:{{BG}};color:{{TEXT}};\"><p style=\"color:{{TEXT}};\">修改后的最新正文。</p><img src=\"{{IMG_0}}\" /></section>"}`,
				},
			}},
		})
	}))
	defer llmSrv.Close()

	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = []settings.Provider{{
			ID: "p_ts4", Name: "TestLLM4", Kind: "openai", Purpose: "text", BaseURL: llmSrv.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "gpt-4o-mini", Label: "Test4"}},
		}}
		return nil
	})

	// Missing previousHtml must return 400.
	rrBad := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/article/typeset", map[string]any{
		"mode":         "sync_html",
		"content":      "修改后的最新正文。",
		"textModelRef": "p_ts4:gpt-4o-mini",
	})
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when previousHtml missing, got %d", rrBad.Code)
	}

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/article/typeset", map[string]any{
		"mode":         "sync_html",
		"title":        "测试同步",
		"content":      "修改后的最新正文。\n\n![图]({{IMG_0}})",
		"previousHtml": `<section style="background:{{BG}};color:{{TEXT}};"><p style="color:{{TEXT}};">旧正文。</p><img src="{{IMG_0}}" /></section>`,
		"imageTokens":  []string{"{{IMG_0}}"},
		"textModelRef": "p_ts4:gpt-4o-mini",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("sync_html failed: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(lastUser, "现有版式 HTML 模板") || !strings.Contains(lastUser, "修改后的最新正文") {
		t.Fatalf("expected previousHtml and updated content in prompt, got: %s", lastUser)
	}
	var resp struct {
		OK   bool   `json:"ok"`
		Mode string `json:"mode"`
		HTML string `json:"html"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if !resp.OK || resp.Mode != "sync_html" || !strings.Contains(resp.HTML, "修改后的最新正文") || !strings.Contains(resp.HTML, "{{IMG_0}}") {
		t.Fatalf("unexpected sync_html response: %+v", resp)
	}
	if count := strings.Count(resp.HTML, handrawTypesetCreditText); count != 1 {
		t.Fatalf("expected 1 typeset credit line after sync_html, got %d in: %s", count, resp.HTML)
	}
	// Verify idempotency when input HTML already includes the credit line.
	again := appendHandrawTypesetCredit(resp.HTML)
	if count := strings.Count(again, handrawTypesetCreditText); count != 1 {
		t.Fatalf("expected appendHandrawTypesetCredit to be idempotent, got %d", count)
	}
}

func TestArticleTypesetBlueprintCompilationAndInstantSync(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	llmCalls := 0
	var capturedUser string

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls++
		var req struct {
			MaxTokens int `json:"max_tokens"`
			Messages  []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 0 {
			capturedUser = req.Messages[len(req.Messages)-1].Content
		}
		if req.MaxTokens > 6144 {
			t.Fatalf("expected compact blueprint max_tokens <= 6144, got %d", req.MaxTokens)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": `{
  "themeName": "蓝图专栏版",
  "summary": "紧凑蓝图渲染全篇，零文字丢失",
  "blueprint": {
    "sectionStyle": "font-family:{{FONT_FAMILY}};font-size:{{FONT_SIZE}};line-height:{{LINE_HEIGHT}};color:{{TEXT}};background:{{BG}};padding:22px 20px;",
    "leadCardHtml": "<section style=\"margin:12px 0;padding:12px;background:{{QUOTE_BG}};border-left:4px solid {{ACCENT}};\">核心导读卡<script>bad()</script></section>",
    "h2Template": "<section style=\"margin:24px 0 12px;\"><span style=\"background:#c84b31;color:#ffffff;padding:2px 8px;\">{{NUM}}</span><h2>{{TEXT}}</h2></section>",
    "h3Template": "<h3 style=\"color:{{ACCENT}};\">{{TEXT}}</h3>",
    "pStyle": "margin:12px 0;color:{{TEXT}};",
    "strongStyle": "font-weight:700;color:{{ACCENT}};",
    "quoteTemplate": "<blockquote style=\"border-left:4px solid {{ACCENT}};background:{{QUOTE_BG}};\">{{TEXT}}</blockquote>",
    "listItemTemplate": "<section style=\"margin:6px 0;\"><span>{{NUM}}</span> <span>{{TEXT}}</span></section>",
    "dividerHtml": "<section style=\"text-align:center;\">✦</section>",
    "insertDividerBeforeH2": true,
    "highlightBlocks": ["B2"],
    "stepListBlocks": ["B4"]
  }
}`,
				},
			}},
		})
	}))
	defer llmSrv.Close()

	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = []settings.Provider{{
			ID: "p_bp", Name: "BlueprintLLM", Kind: "openai", Purpose: "text", BaseURL: llmSrv.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "gpt-4o-mini", Label: "BP"}},
		}}
		return nil
	})

	md := strings.Join([]string{
		"# 我的文章标题",
		"",
		"开篇导语段落，包含**重点加粗**与 [外链](https://example.com)。",
		"",
		"## 第一部分",
		"",
		"这是一段会被标亮成金句卡片的正文。",
		"",
		"![封面图]({{IMG_0}})",
		"",
		"- 步骤一：检查配置",
		"- 步骤二：运行验证",
		"",
		"| 列A | 列B |",
		"| --- | --- |",
		"| 值1 | 值2 |",
		"",
		"```go",
		"fmt.Println(\"ok\")",
		"```",
	}, "\n")

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/article/typeset", map[string]any{
		"mode":         "html",
		"title":        "我的文章标题",
		"content":      md,
		"textModelRef": "p_bp:gpt-4o-mini",
		"currentTheme": map[string]any{
			"accent":  "#c84b31",
			"bg":      "#fffdf9",
			"text":    "#2c2825",
			"quoteBg": "#f9f4ec",
			"border":  "#e6ddd0",
		},
		"imageTokens": []string{"{{IMG_0}}"},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("blueprint html failed: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(capturedUser, "文章结构大纲与区块编号") {
		t.Fatalf("expected compact block skeleton in prompt, got: %s", capturedUser)
	}
	if llmCalls != 1 {
		t.Fatalf("expected 1 LLM call for blueprint html, got %d", llmCalls)
	}

	var resp struct {
		OK                 bool                    `json:"ok"`
		HTML               string                  `json:"html"`
		ThemeName          string                  `json:"themeName"`
		Blueprint          *articleTypesetBlueprint `json:"blueprint"`
		MissingImageTokens []string                `json:"missingImageTokens"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	if !resp.OK || resp.Blueprint == nil || resp.ThemeName != "蓝图专栏版" {
		t.Fatalf("unexpected blueprint resp: %+v", resp)
	}
	if len(resp.MissingImageTokens) != 0 {
		t.Fatalf("expected zero missing image tokens, got %+v", resp.MissingImageTokens)
	}
	if strings.Contains(strings.ToLower(resp.HTML), "<script") {
		t.Fatalf("expected script tag stripped from blueprint leadCardHtml")
	}
	for _, want := range []string{
		"核心导读卡",
		"01",
		"第一部分",
		"重点加粗",
		"https://example.com",
		"{{ACCENT}}",
		"{{IMG_0}}",
		"步骤一：检查配置",
		"值1",
		`fmt.Println(&#34;ok&#34;)`,
		handrawTypesetCreditText,
	} {
		if !strings.Contains(resp.HTML, want) {
			t.Fatalf("expected %q in compiled blueprint html:\n%s", want, resp.HTML)
		}
	}

	// Incremental sync_html with saved blueprint must run locally with 0 LLM calls.
	updatedMD := strings.ReplaceAll(md, "这是一段会被标亮成金句卡片的正文。", "修改后的最新金句内容。")
	rrSync := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/article/typeset", map[string]any{
		"mode":         "sync_html",
		"title":        "我的文章标题",
		"content":      updatedMD,
		"previousHtml": resp.HTML,
		"blueprint":    resp.Blueprint,
		"imageTokens":  []string{"{{IMG_0}}"},
		"textModelRef": "p_bp:gpt-4o-mini",
	})
	if rrSync.Code != http.StatusOK {
		t.Fatalf("blueprint sync_html failed: %d %s", rrSync.Code, rrSync.Body.String())
	}
	if llmCalls != 1 {
		t.Fatalf("expected 0 extra LLM calls on blueprint sync_html, got %d total", llmCalls)
	}
	var syncResp struct {
		OK     bool   `json:"ok"`
		HTML   string `json:"html"`
		Source string `json:"source"`
	}
	_ = json.Unmarshal(rrSync.Body.Bytes(), &syncResp)
	if !syncResp.OK || syncResp.Source != "blueprint_local" || !strings.Contains(syncResp.HTML, "修改后的最新金句内容。") {
		t.Fatalf("unexpected blueprint sync_html resp: %+v", syncResp)
	}
}

func TestShouldRetryWithoutJSONModeSkipsTimeoutsAndRateLimits(t *testing.T) {
	if shouldRetryWithoutJSONMode(context.DeadlineExceeded) {
		t.Fatal("must not retry on context.DeadlineExceeded")
	}
	if shouldRetryWithoutJSONMode(&site.NetworkError{Timeout: true, Err: errors.New("i/o timeout")}) {
		t.Fatal("must not retry on site timeout NetworkError")
	}
	if shouldRetryWithoutJSONMode(&providers.APIError{Status: http.StatusTooManyRequests, Text: "rate limited"}) {
		t.Fatal("must not retry on 429 rate limited")
	}
	if shouldRetryWithoutJSONMode(&site.APIError{Status: http.StatusUnauthorized, Code: "login_required", Message: "auth"}) {
		t.Fatal("must not retry on 401 auth error")
	}
	if shouldRetryWithoutJSONMode(&site.APIError{Status: http.StatusBadRequest, Code: "messages_too_large", Message: "单次对话文本总长度不能超过 120000 字符"}) {
		t.Fatal("must not retry on 400 messages_too_large (#1003)")
	}
	if shouldRetryWithoutJSONMode(&site.APIError{Status: http.StatusBadRequest, Code: "too_many_images", Message: "单次请求最多附带 20 张图片"}) {
		t.Fatal("must not retry on 400 too_many_images (#1003)")
	}
	if shouldRetryWithoutJSONMode(&providers.APIError{Status: http.StatusBadRequest, Text: "maximum context length exceeded"}) {
		t.Fatal("must not retry on 400 maximum context length (#1003)")
	}
	if !shouldRetryWithoutJSONMode(&providers.APIError{Status: http.StatusBadRequest, Text: "response_format unsupported"}) {
		t.Fatal("should allow fallback retry on 400 response_format error")
	}
}

func TestExecuteHostChatWithJSONFallbackSkipsRetryOnMessagesTooLarge(t *testing.T) {
	var calls int
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ai/chat" {
			http.NotFound(w, r)
			return
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"code":"messages_too_large","error":"单次对话文本总长度不能超过 120000 字符"}`))
	}))
	defer mock.Close()

	srv, cancel := setupTestServer(t, mock.URL)
	defer cancel()
	_ = secrets.Set(secrets.SiteToken, "hwt_test_studio")
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.DefaultTextModel = "site:auto"
		return nil
	})

	_, err := srv.executeHostChatWithJSONFallback(context.Background(), hostChatRequest{
		Scene:      "canvas",
		Capability: "text",
		Messages:   []providers.ChatMessage{{Role: "user", Content: "oversized prompt"}},
		JSONMode:   true,
	})
	if err == nil {
		t.Fatal("expected error from oversized /api/ai/chat request")
	}
	if calls != 1 {
		t.Fatalf("expected exactly 1 /api/ai/chat call on 400 messages_too_large, got %d", calls)
	}
}

func TestParseTypesetBlueprintHandlesModelSchemaQuirks(t *testing.T) {
	raw := `{
  "themeName": "实测兼容版",
  "summary": "兼容 {{CONTENT}} 模板与对象型数组",
  "blueprint": {
    "sectionStyle": "background:{{BG}};color:{{TEXT}};",
    "leadCardHtml": "<section>{{CONTENT}}</section>",
    "endingCardHtml": "<section>{{TITLE}}</section>",
    "h2Template": "<h2>{{CONTENT}}</h2>",
    "h3Template": "<h3>{{title}}</h3>",
    "pStyle": "<p style=\"margin:10px 0;color:{{TEXT}};\">{{content}}</p>",
    "strongStyle": "<strong style=\"color:{{ACCENT}};\">{{content}}</strong>",
    "quoteTemplate": "<blockquote>{{CONTENT}}</blockquote>",
    "listItemTemplate": "<div><span>{{NUM}}</span>{{CONTENT}}</div>",
    "highlightBlocks": [{"name":"高亮卡","html":"<section/>"}],
    "stepListBlocks": [{"id":"B2"}]
  }
}`
	bp, name, _, ok := parseTypesetBlueprintOutput(raw)
	if !ok || bp == nil || name != "实测兼容版" {
		t.Fatalf("expected blueprint parse success despite quirks, got ok=%v bp=%+v", ok, bp)
	}
	if len(bp.StepListBlocks) != 1 || bp.StepListBlocks[0] != "B2" {
		t.Fatalf("expected stepListBlocks [B2], got %+v", bp.StepListBlocks)
	}
	blocks := parseTypesetMarkdownBlocks("## 小节\n\n普通**重点**段落。\n\n- 项一")
	out := compileTypesetBlueprintHTML("", blocks, *bp)
	if strings.Contains(out, "{{CONTENT}}") || strings.Contains(out, "{{TITLE}}") {
		t.Fatalf("expected no unfilled template slots in output:\n%s", out)
	}
	if strings.Contains(out, "<p style=\"<p") {
		t.Fatalf("expected pStyle inner CSS extracted cleanly:\n%s", out)
	}
	if !strings.Contains(out, "<h2>小节</h2>") || !strings.Contains(out, "重点") || !strings.Contains(out, "项一") {
		t.Fatalf("expected rendered blocks preserved:\n%s", out)
	}
}

func TestBlueprintPreservesThemeTextTokenAndNormalizesSingleQuotedStyle(t *testing.T) {
	bp := articleTypesetBlueprint{
		H2Template:    `<section style='color:{{TEXT}};font-family:{{FONT_FAMILY}};'><span style="background:{{ACCENT}};">{{NUM}}</span><h2>{{TEXT}}</h2></section>`,
		QuoteTemplate: `<blockquote style="color:{{TEXT}};border-left:3px solid {{ACCENT}};">{{TEXT}}</blockquote>`,
		HighlightBlocks: blueprintBlockRefs{"B1"},
	}
	blocks := parseTypesetMarkdownBlocks("## 第二章 排版\n\n这里是一段重要**加粗**内容。")
	out := compileTypesetBlueprintHTML("", blocks, bp)
	if !strings.Contains(out, `style="color:{{TEXT}};font-family:{{FONT_FAMILY}};"`) {
		t.Fatalf("expected style='...' normalized to double quotes and color:{{TEXT}} preserved, got:\n%s", out)
	}
	if strings.Contains(out, `color:<p`) || strings.Contains(out, `color:第二章`) {
		t.Fatalf("theme {{TEXT}} attribute token was wrongly replaced by body content:\n%s", out)
	}
	if !strings.Contains(out, `<h2>第二章 排版</h2>`) || !strings.Contains(out, `<blockquote style="color:{{TEXT}};`) {
		t.Fatalf("expected content slots rendered cleanly:\n%s", out)
	}
}
