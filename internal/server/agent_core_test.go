package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
)

func setupMockAgentServer(t *testing.T, responder func(turn int, reqBody map[string]any) map[string]any) (*Server, http.Handler, string) {
	t.Helper()
	var mu sync.Mutex
	turn := 0

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		turn++
		cur := turn
		mu.Unlock()

		resp := responder(cur, body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(mockLLM.Close)

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockagent",
			Name:    "MockAgentLLM",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "gpt-agent", Label: "Mock Agent"}},
		})
		st.DefaultTextModel = "mockagent:gpt-agent"
		return nil
	}); err != nil {
		t.Fatalf("settings.Update: %v", err)
	}
	return srv, h, "mockagent:gpt-agent"
}

func TestAgentCoreProfilesAndScopedSessions(t *testing.T) {
	srv, h, _ := setupMockAgentServer(t, func(_ int, _ map[string]any) map[string]any {
		return map[string]any{"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "ok"}}}}
	})

	// 1. GET /api/agent/profiles lists plugins_helper, canvas_architect, article, general
	rrProf := doReq(t, h, srv.Token, http.MethodGet, "/api/agent/profiles", nil)
	if rrProf.Code != 200 {
		t.Fatalf("profiles failed: %d %s", rrProf.Code, rrProf.Body.String())
	}
	var profResp struct {
		Profiles []AgentProfileSummary `json:"profiles"`
	}
	if err := json.Unmarshal(rrProf.Body.Bytes(), &profResp); err != nil {
		t.Fatalf("decode profiles: %v", err)
	}
	ids := map[string]bool{}
	for _, p := range profResp.Profiles {
		ids[p.ID] = true
	}
	for _, want := range []string{"plugins_helper", "canvas_architect", "article", "general"} {
		if !ids[want] {
			t.Fatalf("missing expected profile %q in %+v", want, profResp.Profiles)
		}
	}

	// 2. Scoped sessions isolation (plugins vs canvas)
	rrPut1 := doReq(t, h, srv.Token, http.MethodPut, "/api/agent/sessions/sess_plug_1", map[string]any{
		"scope":    "plugins",
		"profile":  "plugins_helper",
		"title":    "插件排障会话",
		"messages": []map[string]any{{"role": "user", "text": "帮我查日志"}},
	})
	if rrPut1.Code != 200 {
		t.Fatalf("put plugins session: %d %s", rrPut1.Code, rrPut1.Body.String())
	}
	rrPut2 := doReq(t, h, srv.Token, http.MethodPut, "/api/agent/sessions/sess_canvas_1", map[string]any{
		"scope":    "canvas",
		"profile":  "canvas_architect",
		"title":    "画布共创会话",
		"messages": []map[string]any{{"role": "user", "text": "做4页小红书"}},
	})
	if rrPut2.Code != 200 {
		t.Fatalf("put canvas session: %d %s", rrPut2.Code, rrPut2.Body.String())
	}

	rrListPlug := doReq(t, h, srv.Token, http.MethodGet, "/api/agent/sessions?scope=plugins", nil)
	if !strings.Contains(rrListPlug.Body.String(), "sess_plug_1") || strings.Contains(rrListPlug.Body.String(), "sess_canvas_1") {
		t.Fatalf("expected plugins scope isolation, got: %s", rrListPlug.Body.String())
	}

	// 3. Legacy article_chat_session compatibility under GET /api/agent/sessions?scope=article
	rrLeg := doReq(t, h, srv.Token, http.MethodPut, "/api/article/ai-sessions/leg_art_1", map[string]any{
		"title":      "旧文章会话",
		"activeFile": "demo.md",
		"messages":   []map[string]any{{"role": "user", "text": "润色第一段"}},
	})
	if rrLeg.Code != 200 {
		t.Fatalf("put legacy article session: %d %s", rrLeg.Code, rrLeg.Body.String())
	}
	rrArtList := doReq(t, h, srv.Token, http.MethodGet, "/api/agent/sessions?scope=article", nil)
	if !strings.Contains(rrArtList.Body.String(), "leg_art_1") {
		t.Fatalf("expected legacy article_chat_session visible under scope=article, got: %s", rrArtList.Body.String())
	}
}

func TestAgentCoreReadOnlyGuardAndDSMLFallback(t *testing.T) {
	srv, h, modelRef := setupMockAgentServer(t, func(turn int, _ map[string]any) map[string]any {
		if turn == 1 {
			// Emit DSML tool invoke for a write tool while running in read-only mode
			return map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role": "assistant",
						"content": `<｜DSML｜invoke name="manage_extension_action"><｜DSML｜parameter name="action">disable_skill</｜DSML｜parameter><｜DSML｜parameter name="id">guard-sk</｜DSML｜parameter></｜DSML｜invoke>`,
					},
				}},
			}
		}
		return map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "只读模式下无法停用技能。"}}},
		}
	})
	_, _ = srv.skillsManager().InstallInline("guard-sk", "只读保护测试", "不可在只读模式被停用", "正文", "test")

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/agent/run", map[string]any{
		"scope":    "plugins",
		"profile":  "plugins_helper",
		"toolMode": "read-only",
		"modelRef": modelRef,
		"messages": []map[string]any{{"role": "user", "content": "帮我停用 guard-sk"}},
	})
	if rr.Code != 200 {
		t.Fatalf("read-only run failed: %d %s", rr.Code, rr.Body.String())
	}
	sk, err := srv.skillsManager().Get("guard-sk")
	if err != nil || !sk.Enabled {
		t.Fatalf("expected guard-sk to remain enabled in read-only mode, got enabled=%v err=%v", sk.Enabled, err)
	}
}

func TestAgentProfilePluginsHelperToolsAndApproval(t *testing.T) {
	var seenToolOutput string
	var mu sync.Mutex

	srv, h, modelRef := setupMockAgentServer(t, func(turn int, body map[string]any) map[string]any {
		if turn == 1 {
			// Hop 1: native tool call to list_installed_extensions + suggest_plugin_ui_action
			return map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":    "assistant",
						"content": "",
						"tool_calls": []map[string]any{
							{
								"id":   "call_1",
								"type": "function",
								"function": map[string]any{
									"name":      "list_installed_extensions",
									"arguments": `{"kind":"skills"}`,
								},
							},
							{
								"id":   "call_2",
								"type": "function",
								"function": map[string]any{
									"name":      "suggest_plugin_ui_action",
									"arguments": `{"action":"open_smart_skill_install","label":"✨ 打开智能安装 Skill","title":"智能安装入口"}`,
								},
							},
						},
					},
				}},
			}
		}
		// Hop 2: inspect tool outputs and reply cleanly
		b, _ := json.Marshal(body["messages"])
		mu.Lock()
		seenToolOutput = string(b)
		mu.Unlock()
		return map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"role":    "assistant",
					"content": "已为你检查当前 Skill 列表，你可以点击下方按钮打开智能安装。",
				},
			}},
		}
	})

	// Install a test skill so list_installed_extensions finds it
	if _, err := srv.skillsManager().InstallInline("demo-helper-sk", "演示技能", "测试插件帮手读取", "正文", "test"); err != nil {
		t.Fatalf("InstallInline: %v", err)
	}

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/agent/run", map[string]any{
		"scope":    "plugins",
		"profile":  "plugins_helper",
		"modelRef": modelRef,
		"messages": []map[string]any{{"role": "user", "content": "我装了哪些 Skill？怎么装新的？"}},
	})
	if rr.Code != 200 {
		t.Fatalf("agent/run plugins_helper failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Reply     string                `json:"reply"`
		Steps     []harnessResearchStep `json:"steps"`
		Artifacts []AgentArtifact       `json:"artifacts"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode agent/run: %v", err)
	}
	mu.Lock()
	captured := seenToolOutput
	mu.Unlock()
	if !strings.Contains(captured, "demo-helper-sk") {
		t.Fatalf("expected tool output to contain installed skill demo-helper-sk, got: %s", captured)
	}
	if len(resp.Artifacts) != 1 || resp.Artifacts[0].Type != "plugin_action_card" {
		t.Fatalf("expected plugin_action_card artifact, got: %+v", resp.Artifacts)
	}

	// Test human-in-the-loop approval flow for manage_extension_action (disable_skill)
	srv2, h2, modelRef2 := setupMockAgentServer(t, func(turn int, _ map[string]any) map[string]any {
		if turn == 1 {
			return map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"id":   "call_apr_1",
							"type": "function",
							"function": map[string]any{
								"name":      "manage_extension_action",
								"arguments": `{"action":"disable_skill","id":"demo-apr-sk"}`,
							},
						}},
					},
				}},
			}
		}
		return map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "已按你确认停用该 Skill。"}}},
		}
	})
	_, _ = srv2.skillsManager().InstallInline("demo-apr-sk", "待审批技能", "测试审批", "正文", "test")

	// Listen for approval registration in background and approve via POST /api/agent/approval
	doneCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		doneCh <- doReq(t, h2, srv2.Token, http.MethodPost, "/api/agent/run", map[string]any{
			"scope":           "plugins",
			"profile":         "plugins_helper",
			"traceId":         "trace_apr_test",
			"sessionKey":      "sess_apr_test",
			"requireApproval": true,
			"modelRef":        modelRef2,
			"messages":        []map[string]any{{"role": "user", "content": "帮我停用 demo-apr-sk"}},
		})
	}()

	// Poll broker briefly for the registered approval ID and approve it via HTTP
	var approvalID string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		broker := srv2.approvalBroker()
		broker.mu.Lock()
		for id := range broker.pending {
			approvalID = id
			break
		}
		broker.mu.Unlock()
		if approvalID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if approvalID == "" {
		t.Fatalf("expected approval request to be registered in approvalBroker")
	}
	rrApr := doReq(t, h2, srv2.Token, http.MethodPost, "/api/agent/approval", map[string]any{
		"approvalId": approvalID,
		"decision":   "allow_once",
	})
	if rrApr.Code != 200 {
		t.Fatalf("POST /api/agent/approval failed: %d %s", rrApr.Code, rrApr.Body.String())
	}
	rrRun2 := <-doneCh
	if rrRun2.Code != 200 {
		t.Fatalf("approved agent/run failed: %d %s", rrRun2.Code, rrRun2.Body.String())
	}
	skAfter, err := srv2.skillsManager().Get("demo-apr-sk")
	if err != nil || skAfter.Enabled {
		t.Fatalf("expected demo-apr-sk to be disabled after approval, got enabled=%v err=%v", skAfter.Enabled, err)
	}
}

func TestAgentProfileCanvasArchitectProposalArtifact(t *testing.T) {
	srv, h, modelRef := setupMockAgentServer(t, func(turn int, _ map[string]any) map[string]any {
		switch turn {
		case 1:
			// Hop 1: agent calls inspect_current_canvas + propose_canvas_workflow
			return map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{
							{
								"id":   "c1",
								"type": "function",
								"function": map[string]any{
									"name":      "inspect_current_canvas",
									"arguments": `{}`,
								},
							},
							{
								"id":   "c2",
								"type": "function",
								"function": map[string]any{
									"name":      "propose_canvas_workflow",
									"arguments": `{"requirement":"制作一套3页手绘咖啡知识小红书图文工作流","forceFresh":true}`,
								},
							},
						},
					},
				}},
			}
		case 2:
			// Inner call from propose_canvas_workflow -> return empty/invalid JSON so deterministic local fallback builds a guaranteed valid proposal
			return map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "{}"}}},
			}
		default:
			return map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "已为你准备好 3 页咖啡知识图文工作流提案，点击下方一键应用即可。"}}},
			}
		}
	})

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/agent/run", map[string]any{
		"scope":    "canvas",
		"profile":  "canvas_architect",
		"modelRef": modelRef,
		"messages": []map[string]any{{"role": "user", "content": "帮我搭一套 3 页手绘咖啡知识小红书图文流程"}},
	})
	if rr.Code != 200 {
		t.Fatalf("agent/run canvas_architect failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Reply     string          `json:"reply"`
		Artifacts []AgentArtifact `json:"artifacts"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	var foundProposal bool
	for _, a := range resp.Artifacts {
		if a.Type == "canvas_proposal" && a.Data != nil {
			foundProposal = true
		}
	}
	if !foundProposal {
		t.Fatalf("expected canvas_proposal artifact from canvas_architect profile, got: %+v", resp.Artifacts)
	}
}

func TestAgentCoreAttachmentsImageAndText(t *testing.T) {
	var seenMultipart bool
	var seenTextBlock bool
	var seenImageURL bool

	srv, h, modelRef := setupMockAgentServer(t, func(_ int, body map[string]any) map[string]any {
		rawMsgs, _ := body["messages"].([]any)
		for _, rm := range rawMsgs {
			mm, _ := rm.(map[string]any)
			if mm["role"] != "user" {
				continue
			}
			if parts, ok := mm["content"].([]any); ok {
				seenMultipart = true
				for _, pt := range parts {
					pm, _ := pt.(map[string]any)
					if pm["type"] == "text" {
						if strings.Contains(asString(pm["text"]), "<attachment name=\"error.log\"") &&
							strings.Contains(asString(pm["text"]), "ECONNREFUSED") {
							seenTextBlock = true
						}
					}
					if pm["type"] == "image_url" {
						if iu, ok := pm["image_url"].(map[string]any); ok && strings.HasPrefix(asString(iu["url"]), "data:image/png;base64,") {
							seenImageURL = true
						}
					}
				}
			}
		}
		return map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "已收到你的截图和错误日志，定位到端口被占用。"}}},
		}
	})

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/agent/run", map[string]any{
		"scope":    "plugins",
		"profile":  "plugins_helper",
		"modelRef": modelRef,
		"messages": []map[string]any{},
		"attachments": []map[string]any{
			{
				"name":     "error.log",
				"kind":     "text",
				"mimeType": "text/plain",
				"text":     "2026-12-24 ERROR ECONNREFUSED 127.0.0.1:9222",
			},
			{
				"name":     "screenshot.png",
				"kind":     "image",
				"mimeType": "image/png",
				"dataUrl":  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
			},
		},
	})
	if rr.Code != 200 {
		t.Fatalf("agent/run with attachments failed: %d %s", rr.Code, rr.Body.String())
	}
	if !seenMultipart || !seenTextBlock || !seenImageURL {
		t.Fatalf("expected multimodal attachment injection (multipart=%v text=%v image=%v)", seenMultipart, seenTextBlock, seenImageURL)
	}
}
