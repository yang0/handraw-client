package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAgentUIGuideToolsInspectAndHighlightLiveUnregisteredControls(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	tools := srv.buildUIGuideAgentTools()
	byName := map[string]AgentToolSpec{}
	for _, sp := range tools {
		byName[sp.Name] = sp
	}
	inspectTool, ok1 := byName["inspect_current_ui"]
	highlightTool, ok2 := byName["highlight_ui_guide"]
	if !ok1 || !ok2 {
		t.Fatalf("expected inspect_current_ui and highlight_ui_guide tools, got %v", byName)
	}

	req := &AgentRunRequest{
		Context: map[string]any{
			"uiSnapshot": map[string]any{
				"view":      "canvas",
				"viewLabel": "画布工作流",
				"elements": []map[string]any{
					{
						"id":     "canvas.params.sheet",
						"kind":   "button",
						"label":  "⤢ 数据表",
						"region": "画布节点「出图参数」",
						"hint":   "在全屏批量数据表中编辑、导入与 AI 取文件名",
					},
					{
						"id":     "u7",
						"kind":   "button",
						"label":  "自定义测试新按钮",
						"region": "画布节点「第3步 · 批量出图」",
					},
				},
			},
		},
	}

	// 1. Live scan query matches an unregistered runtime element (u7).
	resInspect := inspectTool.Handler(context.Background(), map[string]any{"query": "测试新按钮"}, req, nil)
	if !resInspect.OK || !strings.Contains(resInspect.Output, "[u7]") || !strings.Contains(resInspect.Output, "自定义测试新按钮") {
		t.Fatalf("inspect_current_ui did not surface live unregistered control u7: %+v", resInspect)
	}

	// 2. Highlight both an unregistered live ref (u7) and a semantic anchor.
	resGuide := highlightTool.Handler(context.Background(), map[string]any{
		"title": "设置文件名",
		"steps": []any{
			map[string]any{
				"targetId":      "canvas.params.sheet",
				"title":         "打开批量数据表",
				"text":          "点「⤢ 数据表」进入批量数据表，用表头 ✨ 一键 AI 取文件名。",
				"highlightKind": "round",
			},
			map[string]any{
				"targetId":      "u7",
				"title":         "即时识别的新按钮",
				"text":          "未提前登记的新按钮也能被实时分析并手绘圈出。",
				"highlightKind": "ellipse",
			},
		},
	}, req, nil)
	if !resGuide.OK || len(resGuide.Artifacts) != 1 {
		t.Fatalf("expected 1 ui_guide artifact, got %+v", resGuide)
	}
	art := resGuide.Artifacts[0]
	if art.Type != "ui_guide" {
		t.Fatalf("expected artifact type=ui_guide, got %q", art.Type)
	}
	artData, _ := art.Data.(map[string]any)
	steps, _ := artData["steps"].([]map[string]any)
	if len(steps) != 2 {
		t.Fatalf("expected 2 validated steps, got %d (%#v)", len(steps), art.Data)
	}
	if steps[1]["targetId"] != "u7" || steps[1]["label"] != "自定义测试新按钮" || steps[1]["targetView"] != "canvas" {
		t.Fatalf("unexpected enriched live step: %#v", steps[1])
	}

	// 3. Reject hallucinated targetId.
	resBad := highlightTool.Handler(context.Background(), map[string]any{
		"steps": []any{
			map[string]any{"targetId": "does_not_exist_999", "title": "假按钮", "text": "不应放行"},
		},
	}, req, nil)
	if resBad.OK {
		t.Fatalf("expected hallucinated targetId to be rejected, got OK: %+v", resBad)
	}

	// 4. Reject bare sidebar nav.* without inner targetText.
	resNavOnly := highlightTool.Handler(context.Background(), map[string]any{
		"steps": []any{
			map[string]any{"targetId": "nav.settings", "title": "打开软件设置", "text": "不应只标侧边栏。"},
		},
	}, req, nil)
	if resNavOnly.OK {
		t.Fatalf("expected bare nav.settings sidebar-only step to be rejected, got OK: %+v", resNavOnly)
	}

	// 5. Cross-view inner-page static target resolves standalone comic view, targetText, surface, region, nearbyControls, and defaults autoShow=false (#857, #987).
	resCross := highlightTool.Handler(context.Background(), map[string]any{
		"steps": []any{
			map[string]any{"targetId": "comic.import", "title": "进入有声漫导入小说", "text": "在「🎬 有声漫」工作台导入小说自动拆章。"},
		},
	}, req, nil)
	if !resCross.OK || len(resCross.Artifacts) != 1 {
		t.Fatalf("expected cross-view inner-page guide OK, got %+v", resCross)
	}
	cData, _ := resCross.Artifacts[0].Data.(map[string]any)
	if autoShow, _ := cData["autoShow"].(bool); autoShow {
		t.Fatalf("expected default autoShow=false for inline diagram cards, got true")
	}
	cSteps, _ := cData["steps"].([]map[string]any)
	if len(cSteps) != 1 || cSteps[0]["targetView"] != "comic" || !strings.Contains(asString(cSteps[0]["targetText"]), "导入小说") {
		t.Fatalf("expected targetView=comic with inner targetText, got %#v", cSteps)
	}
	if cSteps[0]["surface"] != "workspace" || asString(cSteps[0]["region"]) == "" {
		t.Fatalf("expected enriched surface=workspace and region, got %#v", cSteps[0])
	}

	// 5b. Dynamic cross-view step targeting standalone targetView="comic" succeeds (#987).
	resCrossComic := highlightTool.Handler(context.Background(), map[string]any{
		"steps": []any{
			map[string]any{
				"targetView":     "comic",
				"targetText":     "剧本改写|合成视频",
				"surface":        "toolbar",
				"region":         "🎬 有声漫 · 5 步流水线顶栏",
				"nearbyControls": []any{"① 阅读拆章", "② 剧本改写", "③ 资产定妆", "⑤ 合成视频"},
				"title":          "改写剧本与合成视频",
				"text":           "按有声漫 5 步流水线完成剧本改写、定妆与配音合成。",
			},
		},
	}, req, nil)
	if !resCrossComic.OK || len(resCrossComic.Artifacts) != 1 {
		t.Fatalf("expected dynamic targetView=comic guide OK, got %+v", resCrossComic)
	}

	// 6. Cross-view dynamic targetView + targetText + surface + nearbyControls is accepted for inline diagrams (#857).
	resCrossText := highlightTool.Handler(context.Background(), map[string]any{
		"steps": []any{
			map[string]any{
				"targetView":     "canvas",
				"targetText":     "电商套图|批量内容工厂",
				"surface":        "workspace",
				"region":         "画布模板库",
				"nearbyControls": []any{"单张海报", "表情包矩阵", "电商套图", "批量内容工厂"},
				"title":          "选用 2D 画布工作流模板",
				"text":           "在画布内选择电商套图或批量内容工厂模板搭建 2D 节点流水线。",
			},
		},
	}, req, nil)
	if !resCrossText.OK || len(resCrossText.Artifacts) != 1 {
		t.Fatalf("expected dynamic targetView+targetText guide OK, got %+v", resCrossText)
	}
	ctData, _ := resCrossText.Artifacts[0].Data.(map[string]any)
	ctSteps, _ := ctData["steps"].([]map[string]any)
	if len(ctSteps) != 1 || ctSteps[0]["targetView"] != "canvas" || ctSteps[0]["targetText"] != "电商套图|批量内容工厂" || ctSteps[0]["surface"] != "workspace" {
		t.Fatalf("unexpected dynamic cross-view step: %#v", ctSteps)
	}

	// 7. Native comic.storyboard & comic.video targets resolve cleanly inside view="comic" (#989).
	resComicSteps := highlightTool.Handler(context.Background(), map[string]any{
		"steps": []any{
			map[string]any{"targetId": "comic.storyboard", "title": "分镜生图", "text": "在有声漫内联分镜导演台规划分镜并批量生图。"},
			map[string]any{"targetId": "comic.video", "title": "合成视频", "text": "在有声漫内联演播室配置多角色配音并合成 MP4。"},
		},
	}, req, nil)
	if !resComicSteps.OK || len(resComicSteps.Artifacts) != 1 {
		t.Fatalf("expected comic.storyboard + comic.video guide OK, got %+v", resComicSteps)
	}
	csData, _ := resComicSteps.Artifacts[0].Data.(map[string]any)
	csSteps, _ := csData["steps"].([]map[string]any)
	if len(csSteps) != 2 || csSteps[0]["targetView"] != "comic" || csSteps[1]["targetView"] != "comic" {
		t.Fatalf("expected both comic.storyboard and comic.video on targetView=comic, got %#v", csSteps)
	}
}

func TestAgentRuntimeToolsAlwaysIncludeUIGuideInReadOnlyMode(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	prof := srv.newGeneralAssistantProfile()
	_, reg, _ := srv.buildAgentRuntimeTools(context.Background(), prof, &AgentRunRequest{}, "read-only")
	if _, ok := reg["inspect_current_ui"]; !ok {
		t.Fatal("expected inspect_current_ui in read-only runtime tools")
	}
	if _, ok := reg["highlight_ui_guide"]; !ok {
		t.Fatal("expected highlight_ui_guide in read-only runtime tools")
	}
}

func TestAppHelpProfileAndKnowledgeSearch(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	prof := srv.resolveAgentProfile("app_help", "help")
	if prof == nil || prof.ID != "app_help" || prof.Scope != "help" {
		t.Fatalf("expected app_help profile, got %+v", prof)
	}
	_, reg, _ := srv.buildAgentRuntimeTools(context.Background(), prof, &AgentRunRequest{}, "read-only")
	for _, want := range []string{"search_app_help_docs", "inspect_current_ui", "highlight_ui_guide"} {
		if _, ok := reg[want]; !ok {
			t.Fatalf("missing expected help tool %q", want)
		}
	}

	res := reg["search_app_help_docs"].Handler(context.Background(), map[string]any{"query": "自定义文件名"}, &AgentRunRequest{}, nil)
	if !res.OK || !strings.Contains(res.Output, "批量出图") || !strings.Contains(res.Output, "_v2") {
		t.Fatalf("unexpected help doc search result: %+v", res)
	}

	voicedRes := reg["search_app_help_docs"].Handler(context.Background(), map[string]any{"query": "有声漫"}, &AgentRunRequest{}, nil)
	if !voicedRes.OK || !strings.Contains(voicedRes.Output, "🎬 有声漫") || !strings.Contains(voicedRes.Output, "view=comic") ||
		!strings.Contains(voicedRes.Output, "④ 分镜生图") || !strings.Contains(voicedRes.Output, "⑤ 合成视频") {
		t.Fatalf("expected voiced-comic help doc to cover standalone 5-step 🎬 有声漫 (view=comic), got: %+v", voicedRes)
	}
	for _, forbiddenJump := range []string{"分镜画布", "漫剧与视频", "小说漫剧与视频工坊", "路径 B", "novel_video", "进入「画布」"} {
		if strings.Contains(voicedRes.Output, forbiddenJump) {
			t.Fatalf("voiced-comic help doc must NEVER tell users to jump to Canvas (%q): %s", forbiddenJump, voicedRes.Output)
		}
	}

	// Colloquial Chinese paraphrases without spaces should still rank the right guides via bigram + synonym matching.
	paraphraseCases := []struct {
		query string
		want  string
	}{
		{"我想把写好的故事加上配音做成视频", "有声漫"},
		{"画出来的人物老是变脸怎么办", "素模基准"},
		{"几百个英语单词怎么批量出图还要按单词改名字", "批量数据表"},
		{"不想花平台余额怎么接自己的模型省点钱", "第三方接口"},
		{"小红书爆款怎么抄作业拆解", "爆款雷达"},
		{"怎么在蒸馏工坊训练自己的选题主编和专栏写手", "蒸馏工坊"},
		{"视频号和抖音视频怎么免ffmpeg提取字幕导出SRT", "纯 Go 免 ffmpeg"},
		{"作品库怎么建作品集连拍叠放AB对比和找回缺失原图", "缺失原图找回"},
		{"精确复刻怎么提取角色进入全屏AI资产架构师", "AI 资产架构师"},
		{"怎么保留原图构图和文字只换画风", "仅换画风"},
	}
	for _, tc := range paraphraseCases {
		r := reg["search_app_help_docs"].Handler(context.Background(), map[string]any{"query": tc.query}, &AgentRunRequest{}, nil)
		if !r.OK || !strings.Contains(r.Output, tc.want) {
			t.Fatalf("colloquial query %q expected %q, got: %+v", tc.query, tc.want, r.Output)
		}
	}

	// Verify #951 live check-in copy: +2 daily free 1K credits (24h) + 1 community point,
	// and free 1K credits continue after monthly point cap.
	checkinRes := reg["search_app_help_docs"].Handler(context.Background(), map[string]any{"query": "每日签到"}, &AgentRunRequest{}, nil)
	if !checkinRes.OK || !strings.Contains(checkinRes.Output, "+2 张今日免费 1K 额度") || !strings.Contains(checkinRes.Output, "月度上限后") || strings.Contains(checkinRes.Output, "不随每日签到增加") {
		t.Fatalf("account_credits_checkin copy out of date: %+v", checkinRes.Output)
	}

	// Verify comic & distill views are valid in UI guide & cross-view highlight resolves cleanly.
	if !validUIGuideViews["comic"] {
		t.Fatal("expected validUIGuideViews to include comic")
	}
	if !validUIGuideViews["distill"] {
		t.Fatal("expected validUIGuideViews to include distill")
	}
	resDistill := reg["highlight_ui_guide"].Handler(context.Background(), map[string]any{
		"steps": []any{
			map[string]any{"targetId": "distill.stage", "title": "进入蒸馏工坊", "text": "按 3 步流程调教选题主编与专栏写手。"},
		},
	}, &AgentRunRequest{}, nil)
	if !resDistill.OK || len(resDistill.Artifacts) != 1 {
		t.Fatalf("expected distill.stage ui_guide to succeed, got %+v", resDistill)
	}

	// System prompt must embed the holistic product capability map so AI understands the full software on Turn 0.
	sys, err := prof.BuildSystem(context.Background(), &AgentRunRequest{})
	if err != nil {
		t.Fatalf("BuildSystem error: %v", err)
	}
	for _, mustKnow := range []string{"手绘风（Handraw）软件全景能力图谱", "🎬 有声漫工作台（view=comic）", "批量数据表", "素模基准", "爆款雷达", "蒸馏工坊", "视频提取字幕", "作品集归档", "AI 资产架构师", "第三方 API Key"} {
		if !strings.Contains(sys, mustKnow) {
			t.Fatalf("app_help system prompt missing core product capability %q", mustKnow)
		}
	}
	if strings.Contains(sys, "article.novel_mode") || strings.Contains(sys, "📖 小说") {
		t.Fatalf("app_help system prompt still references removed article.novel_mode / 📖 小说: %s", sys)
	}
	// Issue #989 guardrail: Help AI & UI guide must describe 🎬 有声漫 as a self-contained 5-step native studio
	// and NEVER instruct users to jump to 🧩 画布 for storyboarding or video synthesis.
	for _, badComicCanvas := range []string{"分镜画布", "漫剧与视频", "小说漫剧与视频工坊", "短篇速出：画布", "canvas.preset.novel_video"} {
		if strings.Contains(sys, badComicCanvas) {
			t.Fatalf("app_help system prompt still routes comic/video to canvas via %q: %s", badComicCanvas, sys)
		}
	}
	hasComicStoryboardTarget := false
	hasCanvas2DPresetsTarget := false
	for _, e := range staticCrossViewHelpEntries {
		if e.TargetID == "canvas.preset.novel_video" {
			t.Fatalf("deprecated canvas.preset.novel_video must be removed from staticCrossViewHelpEntries")
		}
		if e.TargetID == "comic.storyboard" {
			hasComicStoryboardTarget = true
		}
		if e.TargetID == "canvas.presets" {
			hasCanvas2DPresetsTarget = true
		}
		if e.View == "comic" && strings.Contains(e.Description, "画布") {
			t.Fatalf("comic UI guide target %s must not instruct jumping to 画布: %s", e.TargetID, e.Description)
		}
	}
	if !hasComicStoryboardTarget || !hasCanvas2DPresetsTarget {
		t.Fatalf("expected comic.storyboard (%v) and canvas.presets (%v) in staticCrossViewHelpEntries", hasComicStoryboardTarget, hasCanvas2DPresetsTarget)
	}

	// HP-011 guardrail: zero implicit aesthetic words in help KB / UI guide copy.
	forbiddenHP011 := []string{"宣纸", "暖纸", "墨色", "朱红", "朱砂", "印鉴"}
	checkNoHP011 := func(label, text string) {
		for _, badWord := range forbiddenHP011 {
			if strings.Contains(text, badWord) {
				t.Fatalf("HP-011 violation: %s contains forbidden aesthetic word %q", label, badWord)
			}
		}
	}
	checkNoHP011("appProductCapabilityMap", appProductCapabilityMap)
	for _, d := range builtInAppHelpDocs {
		checkNoHP011("builtInAppHelpDocs:"+d.ID, d.Category+" "+d.Title+" "+d.Summary+" "+d.Content)
	}
	for _, e := range staticCrossViewHelpEntries {
		checkNoHP011("staticCrossViewHelpEntries:"+e.TargetID, e.ViewLabel+" "+e.Region+" "+e.Label+" "+e.Description+" "+strings.Join(e.NearbyControls, " "))
	}

	// Issue #919 guardrail: zero deprecated 「原样精仿 / 1:1 原图直参」 wording in help KB / UI guide.
	removedExactCopy := []string{"原样精仿", "1:1 原图直参"}
	checkNoRemovedExact := func(label, text string) {
		for _, badWord := range removedExactCopy {
			if strings.Contains(text, badWord) {
				t.Fatalf("deprecated exact remix copy violation: %s still contains %q", label, badWord)
			}
		}
	}
	checkNoRemovedExact("appProductCapabilityMap", appProductCapabilityMap)
	for _, d := range builtInAppHelpDocs {
		checkNoRemovedExact("builtInAppHelpDocs:"+d.ID, d.Category+" "+d.Title+" "+d.Summary+" "+d.Content+" "+strings.Join(d.Keywords, " "))
	}
	for _, e := range staticCrossViewHelpEntries {
		checkNoRemovedExact("staticCrossViewHelpEntries:"+e.TargetID, e.ViewLabel+" "+e.Region+" "+e.Label+" "+e.Description+" "+e.TargetText+" "+strings.Join(e.NearbyControls, " "))
	}

	allRes := reg["search_app_help_docs"].Handler(context.Background(), map[string]any{}, &AgentRunRequest{}, nil)
	if !allRes.OK || !strings.Contains(allRes.Output, "快速上手") || !strings.Contains(allRes.Output, "每日签到") || !strings.Contains(allRes.Output, "蒸馏工坊") {
		t.Fatalf("unexpected help doc toc result: %+v", allRes)
	}
}

func TestHelpScopeSessionPersistenceAndDelete(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	// Save a help session
	rrPut := doReq(t, h, srv.Token, http.MethodPut, "/api/agent/sessions/ags_help_demo", map[string]any{
		"scope":   "help",
		"profile": "app_help",
		"title":   "怎么自定义文件名",
		"messages": []map[string]any{
			{"role": "user", "text": "怎么给每张图设文件名"},
			{"role": "assistant", "reply": "可以在批量出图节点设置。"},
		},
	})
	if rrPut.Code != http.StatusOK {
		t.Fatalf("PUT session HTTP %d: %s", rrPut.Code, rrPut.Body.String())
	}

	// List help sessions
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/agent/sessions?scope=help&limit=20", nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("GET sessions HTTP %d: %s", rrList.Code, rrList.Body.String())
	}
	var listResp struct {
		Items []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rrList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].ID != "ags_help_demo" {
		t.Fatalf("expected 1 help session, got %+v", listResp.Items)
	}

	// Delete help session
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/agent/sessions/ags_help_demo", nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("DELETE session HTTP %d: %s", rrDel.Code, rrDel.Body.String())
	}
	rrList2 := doReq(t, h, srv.Token, http.MethodGet, "/api/agent/sessions?scope=help&limit=20", nil)
	var listResp2 struct {
		Items []any `json:"items"`
	}
	_ = json.Unmarshal(rrList2.Body.Bytes(), &listResp2)
	if len(listResp2.Items) != 0 {
		t.Fatalf("expected 0 help sessions after delete, got %d", len(listResp2.Items))
	}
}
