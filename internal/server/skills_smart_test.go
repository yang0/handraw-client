package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/skills"
)

func makeSkillTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		_, _ = w.Write([]byte(content))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func doMultipartUpload(t *testing.T, h http.Handler, token, path, field, filename string, raw []byte, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = fw.Write(raw)
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8787"+path, &body)
	req.Host = "127.0.0.1:8787"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Handraw-Token", token)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestSkillSmartInstallNonStandardAndSuiteOrganize(t *testing.T) {
	var mu sync.Mutex
	var nextReply string

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		rep := nextReply
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"role": "assistant", "content": rep}},
			},
		})
	}))
	defer mockLLM.Close()

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mocksk",
			Name:    "MockSkillAI",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "gpt-sk", Label: "Mock"}},
		})
		st.DefaultTextModel = "mocksk:gpt-sk"
		return nil
	}); err != nil {
		t.Fatalf("settings.Update: %v", err)
	}

	// 1. Non-standard repo ZIP (0 SKILL.md) -> AI converts to 1 entry + 1 sub skill -> commit installs both
	nonStdZip := makeSkillTestZip(t, map[string]string{
		"copy-pack-main/README.md":          "# 爆款文案库\n包含总控方法与标题改写提示词",
		"copy-pack-main/prompts/headline.md": "用反常识对比写小红书标题",
	})
	mu.Lock()
	nextReply = `{"note":"已将非规范文案仓库提炼为1个总入口与1个标题子技能","suite":{"suiteId":"copy-pack","suiteName":"爆款文案工具箱","suiteKind":"router"},"skills":[{"id":"copy-pack","name":"爆款文案总入口","description":"统筹调度文案创作与标题打磨","role":"entry","content":"---\nname: 爆款文案总入口\ndescription: 统筹调度文案创作与标题打磨\n---\n\n先判断需求，再调度子技能。"},{"id":"copy-pack-headline","name":"爆款标题改写","description":"用反常识对比打磨高点击标题","role":"sub","content":"---\nname: 爆款标题改写\ndescription: 用反常识对比打磨高点击标题\n---\n\n输出3版高反差标题。"}]}`
	mu.Unlock()

	rrAnalyze := doMultipartUpload(t, h, srv.Token, "/api/skills/smart-analyze", "file", "copy-pack.zip", nonStdZip, map[string]string{
		"modelRef": "mocksk:gpt-sk",
		"useAi":    "1",
	})
	if rrAnalyze.Code != 200 {
		t.Fatalf("smart-analyze non-standard failed: %d %s", rrAnalyze.Code, rrAnalyze.Body.String())
	}
	var anResp struct {
		Mode        string                 `json:"mode"`
		AIConverted bool                   `json:"aiConverted"`
		PlanID      string                 `json:"planId"`
		Items       []SmartInstallPlanItem `json:"items"`
	}
	if err := json.Unmarshal(rrAnalyze.Body.Bytes(), &anResp); err != nil {
		t.Fatalf("decode analyze: %v", err)
	}
	if anResp.Mode != "preview" || !anResp.AIConverted || len(anResp.Items) != 2 {
		t.Fatalf("unexpected analyze response: %+v", anResp)
	}

	rrCommit := doReq(t, h, srv.Token, http.MethodPost, "/api/skills/smart-commit", map[string]any{
		"planId":  anResp.PlanID,
		"flatten": false,
		"items":   anResp.Items,
	})
	if rrCommit.Code != 200 {
		t.Fatalf("smart-commit failed: %d %s", rrCommit.Code, rrCommit.Body.String())
	}

	// Verify hierarchy persisted on disk
	entrySk, err := srv.skillsManager().Get("copy-pack")
	if err != nil || entrySk.Role != skills.SkillRoleEntry || entrySk.SuiteID != "copy-pack" {
		t.Fatalf("unexpected entry skill: %+v err=%v", entrySk, err)
	}
	subSk, err := srv.skillsManager().Get("copy-pack-headline")
	if err != nil || subSk.Role != skills.SkillRoleSub || subSk.ParentID != "copy-pack" {
		t.Fatalf("unexpected sub skill: %+v err=%v", subSk, err)
	}

	// 2. Suite toggle via PATCH /api/skills/suites/{suiteId}
	rrSuiteOff := doReq(t, h, srv.Token, http.MethodPatch, "/api/skills/suites/copy-pack", map[string]any{
		"enabled": false,
	})
	if rrSuiteOff.Code != 200 {
		t.Fatalf("suite toggle failed: %d %s", rrSuiteOff.Code, rrSuiteOff.Body.String())
	}
	subAfterOff, _ := srv.skillsManager().Get("copy-pack-headline")
	if subAfterOff.Enabled {
		t.Fatalf("expected child sub-skill disabled when suite disabled")
	}

	// 3. Organize preview + apply resetAll
	rrOrgPrev := doReq(t, h, srv.Token, http.MethodPost, "/api/skills/organize/preview", map[string]any{
		"useAi": false,
	})
	if rrOrgPrev.Code != 200 {
		t.Fatalf("organize preview failed: %d %s", rrOrgPrev.Code, rrOrgPrev.Body.String())
	}
	rrReset := doReq(t, h, srv.Token, http.MethodPost, "/api/skills/organize/apply", map[string]any{
		"resetAll": true,
	})
	if rrReset.Code != 200 {
		t.Fatalf("organize reset failed: %d %s", rrReset.Code, rrReset.Body.String())
	}
	subFlattened, _ := srv.skillsManager().Get("copy-pack-headline")
	if subFlattened.SuiteID != "" || subFlattened.Role != skills.SkillRoleStandalone {
		t.Fatalf("expected flattened standalone skill, got %+v", subFlattened)
	}
}

func TestResolveActiveSkillsHierarchyProgressiveDisclosure(t *testing.T) {
	all := []skills.Skill{
		{ID: "standalone-a", Name: "独立技能A", Enabled: true, Role: skills.SkillRoleStandalone, Body: "Body A"},
		{ID: "dbs", Name: "商业工具箱", Enabled: true, SuiteID: "dbs", SuiteKind: skills.SuiteKindRouter, Role: skills.SkillRoleEntry, Body: "主入口规则"},
		{ID: "dbs-action", Name: "执行阻滞诊断", Description: "阿德勒心理学诊断拖延", Enabled: true, SuiteID: "dbs", Role: skills.SkillRoleSub, ParentID: "dbs", Body: "完整子技能正文"},
		{ID: "dbs-disabled", Name: "已停用子技能", Description: "不应出现在索引", Enabled: false, SuiteID: "dbs", Role: skills.SkillRoleSub, ParentID: "dbs", Body: "停用正文"},
	}

	// 1. Global auto-load (explicitIDs == nil) skips collapsed sub-skills & appends compact child index to entry skill
	active, _, _ := resolveActiveSkills(all, nil, "帮我分析业务")
	if len(active) != 2 {
		t.Fatalf("expected only 2 top-level skills in global load (skipping collapsed sub), got %d: %+v", len(active), active)
	}
	var entryBody string
	for _, sk := range active {
		if sk.ID == "dbs" {
			entryBody = sk.Body
		}
	}
	if !strings.Contains(entryBody, "dbs-action") || strings.Contains(entryBody, "dbs-disabled") {
		t.Fatalf("expected entry body to carry enabled child index only, got: %s", entryBody)
	}

	// 2. Direct slash invocation of a collapsed sub-skill loads its full body
	activeSub, invoked, _ := resolveActiveSkills(all, nil, "/dbs-action 我一直拖延")
	if invoked != "dbs-action" || len(activeSub) == 0 || activeSub[0].ID != "dbs-action" || activeSub[0].Body != "完整子技能正文" {
		t.Fatalf("expected slash invocation to load full sub-skill body, invoked=%q active=%+v", invoked, activeSub)
	}
}
