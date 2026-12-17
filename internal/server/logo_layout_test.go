package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/resources"
)

func TestBuiltinLogoLayoutsAndPureModeEnforcement(t *testing.T) {
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := srv.Handler()

	// Load the real embedded builtin pack so LG-001..LG-018 and styles exist cleanly
	builtinDir := t.TempDir()
	if err := resources.EnsureBuiltin(builtinDir); err != nil {
		t.Fatalf("EnsureBuiltin failed: %v", err)
	}
	builtinPack, err := resources.Load(builtinDir)
	if err != nil {
		t.Fatalf("resources.Load failed: %v", err)
	}
	srv.PackDir = builtinDir
	resources.SetCurrent(builtinPack)

	// 1. Verify builtin pack includes all 18 LG-001..LG-018 layouts under "logo" category
	p := srv.Pack()
	if p == nil {
		t.Fatalf("expected non-nil pack")
	}
	logoCount := 0
	for _, l := range p.Layouts {
		if strings.HasPrefix(l.ID, "LG-") {
			if l.Category != "logo" {
				t.Fatalf("expected layout %s category=logo, got %q", l.ID, l.Category)
			}
			if strings.TrimSpace(l.PromptZh) == "" {
				t.Fatalf("expected non-empty PromptZh on %s", l.ID)
			}
			logoCount++
		}
	}
	if logoCount != 18 {
		t.Fatalf("expected 18 builtin logo layouts (LG-001..LG-018), got %d", logoCount)
	}
	if ver := resources.BuiltinVersion(); ver == "" || ver == "0.0.0" || !strings.HasPrefix(ver, "2.") {
		t.Fatalf("expected builtin v2.x version, got %q", ver)
	}

	// 2. POST /api/prompt with LG-001 forces pure mode (no GraphicTextSuffix)
	rrPrompt := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"style":  "FA-002",
		"layout": "LG-001",
		"theme":  "极简狐狸书店标志",
		"mode":   "graphic-text",
	})
	if rrPrompt.Code != http.StatusOK {
		t.Fatalf("POST /api/prompt failed: %d %s", rrPrompt.Code, rrPrompt.Body.String())
	}
	var promptResp struct {
		Result prompt.Result `json:"result"`
	}
	_ = json.Unmarshal(rrPrompt.Body.Bytes(), &promptResp)
	if promptResp.Result.GraphicText {
		t.Fatalf("expected graphicText=false for LG-001")
	}
	if strings.Contains(promptResp.Result.Primary, "文字参与构图") || strings.Contains(promptResp.Result.Primary, "图片必须有文字") {
		t.Fatalf("logo prompt must not contain graphic-text suffix, got: %s", promptResp.Result.Primary)
	}
	if !strings.Contains(promptResp.Result.Primary, srv.Rules().LogoDesignInstruction) {
		t.Fatalf("logo prompt must contain LogoDesignInstruction, got: %s", promptResp.Result.Primary)
	}

	if strings.Contains(promptResp.Result.Primary, "画面文字语言：") {
		t.Fatalf("logo prompt must not contain 画面文字语言： directive, got: %s", promptResp.Result.Primary)
	}

	// 3. POST /api/studio/chat-plan preserves LG-001 layout while forcing Common.Mode=pure-image
	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/studio/chat-plan", map[string]any{
		"message": "帮我设计一个极简书店Logo",
		"selected": map[string]any{
			"style1": "FA-002",
			"layout": "LG-001",
			"mode":   "graphic-text",
		},
	})
	if rrPlan.Code != http.StatusOK {
		t.Fatalf("POST /api/studio/chat-plan failed: %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	var planResp chatPlanResponse
	_ = json.Unmarshal(rrPlan.Body.Bytes(), &planResp)
	if planResp.Common.Mode != "pure-image" {
		t.Fatalf("expected chat-plan Common.Mode=pure-image for LG-001, got %q", planResp.Common.Mode)
	}
	if len(planResp.Items) == 0 || planResp.Items[0].Layout != "LG-001" {
		t.Fatalf("expected chat-plan item to preserve Layout=LG-001, got %+v", planResp.Items)
	}
}
