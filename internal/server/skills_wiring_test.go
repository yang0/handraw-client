package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/skills"
	"github.com/yang0/handraw-client/internal/viral"
)

func TestResolveActiveSkillsSkipsDisabledGlobalSkills(t *testing.T) {
	all := []skills.Skill{
		{ID: "enabled-sk", Name: "已启用", Enabled: true, Body: "OK"},
		{ID: "disabled-sk", Name: "已禁用", Enabled: false, Body: "NO"},
	}

	active, invoked, _ := resolveActiveSkills(all, []string{"enabled-sk", "disabled-sk"}, "请帮我润色")
	if invoked != "" {
		t.Fatalf("unexpected invoked id: %q", invoked)
	}
	if len(active) != 1 || active[0].ID != "enabled-sk" {
		t.Fatalf("expected only enabled-sk, got %+v", active)
	}

	active2, invoked2, cleaned := resolveActiveSkills(all, []string{"disabled-sk"}, "/disabled-sk 帮我写")
	if invoked2 != "" {
		t.Fatalf("disabled skill should not be slash-invoked, got %q", invoked2)
	}
	if len(active2) != 0 {
		t.Fatalf("expected no active skills when only disabled skill passed, got %+v", active2)
	}
	if cleaned != "/disabled-sk 帮我写" {
		t.Fatalf("expected text untouched when slash skill is disabled, got %q", cleaned)
	}
}

func TestSkillsWiredIntoBatchCanvasViralAndArticlePlan(t *testing.T) {
	var mu sync.Mutex
	var capturedAll string
	var nextReply string

	mockText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		var buf strings.Builder
		for _, m := range body.Messages {
			buf.WriteString("[")
			buf.WriteString(m.Role)
			buf.WriteString("]")
			switch v := m.Content.(type) {
			case string:
				buf.WriteString(v)
			default:
				b, _ := json.Marshal(v)
				buf.Write(b)
			}
			buf.WriteString("\n")
		}
		mu.Lock()
		capturedAll = buf.String()
		reply := nextReply
		mu.Unlock()

		resp := map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"role": "assistant", "content": reply}},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mockText.Close()

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockskill",
			Name:    "MockSkill",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockText.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "mock-model", Label: "Mock Model"}},
		})
		st.DefaultTextModel = "mockskill:mock-model"
		return nil
	}); err != nil {
		t.Fatalf("update provider failed: %v", err)
	}

	mgr := srv.skillsManager()
	if _, err := mgr.InstallInline("story-pace", "节奏分镜", "测试节奏分镜技能", "SKILL_TOKEN_ACTIVE_PACE：第1页用强烈悬念动作开场。", "test"); err != nil {
		t.Fatalf("install active skill failed: %v", err)
	}
	if _, err := mgr.InstallInline("muted-sk", "停用技能", "测试停用技能", "SKILL_TOKEN_DISABLED_SHOULD_NOT_APPEAR", "test"); err != nil {
		t.Fatalf("install disabled skill failed: %v", err)
	}
	if _, err := mgr.SetEnabled("muted-sk", false); err != nil {
		t.Fatalf("disable skill failed: %v", err)
	}

	getCaptured := func() string {
		mu.Lock()
		defer mu.Unlock()
		return capturedAll
	}

	// 1. canvasAssistant (free canvas split scenes)
	mu.Lock()
	nextReply = `{"nodes":[{"id":"p1","type":"parameters","mode":"zip","fields":{"prompt":["场景1：林夏在雨夜便利店门口收起黑伞。","场景2：林夏在灯光下拆开湿透的信封。"],"layout":["SB-006","SB-003"]}},{"id":"o1","type":"output","repeat":1}],"edges":[]}`
	mu.Unlock()
	rrCanvas := doReq(t, h, srv.Token, "POST", "/api/canvas/assistant", map[string]any{
		"prompt":   "拆分2页故事分镜",
		"modelRef": "mockskill:mock-model",
		"skillIds": []string{"story-pace", "muted-sk"},
	})
	if rrCanvas.Code != 200 {
		t.Fatalf("canvasAssistant failed: %d %s", rrCanvas.Code, rrCanvas.Body.String())
	}
	if got := getCaptured(); !strings.Contains(got, "SKILL_TOKEN_ACTIVE_PACE") || strings.Contains(got, "SKILL_TOKEN_DISABLED_SHOULD_NOT_APPEAR") || !strings.Contains(got, "Skill 与分镜铁律边界") {
		t.Fatalf("canvasAssistant prompt missing active skill/guardrail or leaked disabled skill: %s", got)
	}

	// 2. articlePlan
	mu.Lock()
	nextReply = `{"cover":{"theme":"封面画面","ratio":"2.35:1"},"inline":[{"anchor":"正文","theme":"插图画面","ratio":"4:3"}]}`
	mu.Unlock()
	rrPlan := doReq(t, h, srv.Token, "POST", "/api/article/plan", map[string]any{
		"title":    "测试文章",
		"content":  "这是测试文章正文第一段，讲分镜节奏与配图规划。",
		"modelRef": "mockskill:mock-model",
		"skillIds": []string{"story-pace", "muted-sk"},
	})
	if rrPlan.Code != 200 {
		t.Fatalf("articlePlan failed: %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	if got := getCaptured(); !strings.Contains(got, "SKILL_TOKEN_ACTIVE_PACE") || strings.Contains(got, "SKILL_TOKEN_DISABLED_SHOULD_NOT_APPEAR") || !strings.Contains(got, "Skill 与输出契约边界") {
		t.Fatalf("articlePlan prompt missing active skill/guardrail or leaked disabled skill: %s", got)
	}

	// 3. xhs_batch planTopicSlides
	mu.Lock()
	nextReply = `{"slides":[{"role":"cover","title":"开场","theme":"主题：林夏在雨夜便利店门口收伞，神色警惕。\n文案：深夜收到匿名信"},{"role":"body","title":"拆信","theme":"主题：林夏在柜台灯下拆开湿信封，看到红字地址。\n文案：信封里只有一行字"}]}`
	mu.Unlock()
	b := &XHSBatchDoc{
		ID:           "batch_skill_test",
		WorkflowKind: WorkflowKindXHSBatch,
		CopyConfig:   BatchCopyConfig{ModelRef: "mockskill:mock-model"},
		PlanSkillIDs: []string{"story-pace", "muted-sk"},
		Items:        []BatchTopicItem{{Topic: "雨夜匿名信", ImageCount: 2, Enabled: true}},
	}
	slides, _, _, err := srv.xhsBatch().planTopicSlides(context.Background(), b, 0)
	if err != nil || len(slides) != 2 {
		t.Fatalf("planTopicSlides failed: err=%v len=%d", err, len(slides))
	}
	if got := getCaptured(); !strings.Contains(got, "SKILL_TOKEN_ACTIVE_PACE") || strings.Contains(got, "SKILL_TOKEN_DISABLED_SHOULD_NOT_APPEAR") || !strings.Contains(got, "Skill 与分镜铁律边界") {
		t.Fatalf("planTopicSlides prompt missing active skill/guardrail or leaked disabled skill: %s", got)
	}

	// 4. viralAnalyze & viralTranscriptPolish
	item, err := srv.saveViralItem(viral.Item{
		ID:          "viral_skill_test",
		Platform:    "douyin",
		ContentType: "video",
		Title:       "测试爆款视频",
		RawText:     "这是测试视频文案",
		Transcript: &viral.Transcript{
			Source:  "native_subtitle",
			RawText: "嗯那个今天给大家讲一个故事就是说雨夜便利店门口发生的事。",
		},
	})
	if err != nil {
		t.Fatalf("saveViralItem failed: %v", err)
	}

	mu.Lock()
	nextReply = `{"hookFormula":"悬念公式","whyItWorked":"强反差","structure":["开头","反转","结尾"],"visualStyleNotes":"高对比","recommendedStyles":["SB-006"],"titleTemplates":["模板1"]}`
	mu.Unlock()
	rrAnalyze := doReq(t, h, srv.Token, "POST", "/api/viral/"+item.ID+"/analyze", map[string]any{
		"modelRef": "mockskill:mock-model",
		"skillIds": []string{"story-pace", "muted-sk"},
	})
	if rrAnalyze.Code != 200 {
		t.Fatalf("viralAnalyze failed: %d %s", rrAnalyze.Code, rrAnalyze.Body.String())
	}
	if got := getCaptured(); !strings.Contains(got, "SKILL_TOKEN_ACTIVE_PACE") || strings.Contains(got, "SKILL_TOKEN_DISABLED_SHOULD_NOT_APPEAR") || !strings.Contains(got, "Skill 与输出契约边界") {
		t.Fatalf("viralAnalyze prompt missing active skill/guardrail or leaked disabled skill: %s", got)
	}

	mu.Lock()
	nextReply = `{"hook":"雨夜便利店门口发生的事","keyPoints":["雨夜","便利店"],"cleanScript":"今天给大家讲一个故事，雨夜便利店门口发生的事。"}`
	mu.Unlock()
	rrPolish := doReq(t, h, srv.Token, "POST", "/api/viral/"+item.ID+"/transcript/polish", map[string]any{
		"modelRef": "mockskill:mock-model",
		"skillIds": []string{"story-pace", "muted-sk"},
	})
	if rrPolish.Code != 200 {
		t.Fatalf("viralTranscriptPolish failed: %d %s", rrPolish.Code, rrPolish.Body.String())
	}
	if got := getCaptured(); !strings.Contains(got, "SKILL_TOKEN_ACTIVE_PACE") || strings.Contains(got, "SKILL_TOKEN_DISABLED_SHOULD_NOT_APPEAR") || !strings.Contains(got, "Skill 与输出契约边界") {
		t.Fatalf("viralTranscriptPolish prompt missing active skill/guardrail or leaked disabled skill: %s", got)
	}
}
