package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
)

func TestChatPlanAutoSwitchesToPureImageWhenNoTextRequested(t *testing.T) {
	p := &resources.Pack{
		Styles:  []resources.Style{{Number: "FA-001", NameZh: "水彩手绘", Traits: "柔和"}},
		Layouts: []resources.Layout{{ID: "SC-008", Name: "留白封面卡"}},
	}
	sel := chatPlanSelected{Style1: "FA-001", Mode: "graphic-text", Ratio: "3:4"}

	// Case 1: LLM Skill returned pure-image while user defaulted to graphic-text.
	rawPure := json.RawMessage(`{
		"intent": "preserve_input",
		"kind": "single",
		"reply": "已按你的要求设为纯图模式",
		"common": {"style1": "FA-001", "mode": "pure-image", "ratio": "3:4"},
		"items": [{"index": 1, "title": "秋日橘猫", "subject": "秋日森林里的橘猫，不要有文字", "displayCopy": "秋日橘猫", "layout": "SC-008", "ratio": "3:4"}]
	}`)
	resp, err := parseAndNormalizeChatPlan(rawPure, p, sel, "provider")
	if err != nil {
		t.Fatalf("parseAndNormalizeChatPlan failed: %v", err)
	}
	finalizeChatPlanWithOverrides(resp, p, communityCatalogSnapshot{}, sel, "秋日森林里的橘猫，不要有文字")
	if resp.Common.Mode != "pure-image" || !resp.Common.ModeOverride {
		t.Fatalf("expected mode=pure-image modeOverride=true, got mode=%q override=%v", resp.Common.Mode, resp.Common.ModeOverride)
	}
	if resp.Items[0].DisplayCopy != "" || resp.Items[0].Layout != "" {
		t.Fatalf("expected displayCopy and non-logo layout cleared, got %+v", resp.Items[0])
	}

	// Case 2: LLM forgot and returned graphic-text, but user explicitly asked for no text.
	rawGraphic := json.RawMessage(`{
		"intent": "preserve_input",
		"kind": "single",
		"reply": "已规划单图",
		"common": {"style1": "FA-001", "mode": "graphic-text", "ratio": "3:4"},
		"items": [{"index": 1, "title": "雪山日出", "subject": "雪山日出，画面中不要出现任何文字", "displayCopy": "雪山", "layout": "SC-008", "ratio": "3:4"}]
	}`)
	resp2, err := parseAndNormalizeChatPlan(rawGraphic, p, sel, "provider")
	if err != nil {
		t.Fatalf("parseAndNormalizeChatPlan failed: %v", err)
	}
	finalizeChatPlanWithOverrides(resp2, p, communityCatalogSnapshot{}, sel, "雪山日出，画面中不要出现任何文字")
	if resp2.Common.Mode != "pure-image" || !resp2.Common.ModeOverride {
		t.Fatalf("expected fallback auto pure-image override, got mode=%q override=%v", resp2.Common.Mode, resp2.Common.ModeOverride)
	}

	// Case 3: Quality instruction ("不要有文字重叠") must NOT turn off graphic-text mode.
	rawQuality := json.RawMessage(`{
		"intent": "preserve_input",
		"kind": "single",
		"reply": "已规划单图",
		"common": {"style1": "FA-001", "mode": "graphic-text", "ratio": "3:4"},
		"items": [{"index": 1, "title": "早安咖啡", "subject": "早安咖啡海报，不要有文字重叠", "displayCopy": "早安", "layout": "SC-008", "ratio": "3:4"}]
	}`)
	resp3, err := parseAndNormalizeChatPlan(rawQuality, p, sel, "provider")
	if err != nil {
		t.Fatalf("parseAndNormalizeChatPlan failed: %v", err)
	}
	finalizeChatPlanWithOverrides(resp3, p, communityCatalogSnapshot{}, sel, "早安咖啡海报，不要有文字重叠")
	if resp3.Common.Mode != "graphic-text" || resp3.Common.ModeOverride {
		t.Fatalf("expected graphic-text preserved for quality constraint, got mode=%q override=%v", resp3.Common.Mode, resp3.Common.ModeOverride)
	}

	// Case 4: User explicitly selected pure-image already -> ModeOverride must remain false.
	selPure := chatPlanSelected{Style1: "FA-001", Mode: "pure-image", Ratio: "3:4"}
	resp4, err := parseAndNormalizeChatPlan(rawPure, p, selPure, "provider")
	if err != nil {
		t.Fatalf("parseAndNormalizeChatPlan failed: %v", err)
	}
	if resp4.Common.Mode != "pure-image" || resp4.Common.ModeOverride {
		t.Fatalf("expected modeOverride=false when user already chose pure-image, got mode=%q override=%v", resp4.Common.Mode, resp4.Common.ModeOverride)
	}

	// Case 5: buildPrompt endpoint also suppresses graphic-text suffix on explicit no-text theme.
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	rr := doReq(t, srv.Handler(), srv.Token, "POST", "/api/prompt", map[string]any{
		"style": "FA-001",
		"theme": "秋日森林里的橘猫，不要有文字",
		"mode":  "graphic-text",
	})
	if rr.Code != 200 {
		t.Fatalf("buildPrompt failed: %d %s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "【图文模式") {
		t.Fatalf("expected buildPrompt to suppress graphic-text suffix, got: %s", rr.Body.String())
	}
}
