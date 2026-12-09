package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestArticleSlotsClearsCoverLayoutAndNormalizesInlineLayout(t *testing.T) {
	raw := json.RawMessage(`{
		"recommendedStyles": ["FA-002"],
		"slots": [
			{
				"role": "cover",
				"anchor": "",
				"title": "文章封面",
				"theme": "封面主标题：「测试封面」。留白构图，简体中文排版。",
				"layout": "SC-014:留白驱动主视觉信息卡"
			},
			{
				"role": "inline",
				"anchor": "第一段正文内容用于测试定位。",
				"title": "核心流程",
				"theme": "展示三步工作流的清晰图解。",
				"layout": "IG-001:金字塔层级信息图"
			},
			{
				"role": "inline",
				"anchor": "第二段正文内容用于测试空格后缀。",
				"title": "对比图",
				"theme": "左右对比两种方案的差异。",
				"layout": "IG-004 双栏对比卡"
			}
		]
	}`)
	content := "第一段正文内容用于测试定位。\n\n第二段正文内容用于测试空格后缀。"
	slots, _ := articleSlotsWithScope(raw, "测试标题", content, "2.35:1", "4:3", "both")
	if len(slots) != 3 {
		t.Fatalf("expected 3 slots, got %d", len(slots))
	}
	if got, _ := slots[0]["layout"].(string); got != "" {
		t.Fatalf("expected cover layout cleared to empty string, got %q", got)
	}
	if got, _ := slots[1]["layout"].(string); got != "IG-001" {
		t.Fatalf("expected inline layout stripped to IG-001, got %q", got)
	}
	if got, _ := slots[2]["layout"].(string); got != "IG-004" {
		t.Fatalf("expected inline layout stripped to IG-004, got %q", got)
	}
}

func TestArticlePlanDoesNotInheritGlobalHarnessDefaultTextModel(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.DefaultTextModel = "harness:nonexistent-cli"
		st.SceneModels = map[string]string{
			"articleEdit": "harness:nonexistent-cli",
		}
		return nil
	}); err != nil {
		t.Fatalf("settings.Update: %v", err)
	}

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/article/plan", map[string]any{
		"title":     "恢复文章配图规划",
		"content":   "这是一篇用于验证文章配图规划不会误继承全局本地 Harness 默认文本模型的测试文章。",
		"planScope": "cover",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/article/plan failed with %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Source string           `json:"source"`
		Slots  []map[string]any `json:"slots"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Source == "harness" {
		t.Fatalf("expected articlePlan not to route to harness when sceneModels.articlePlan is unset, got source=%q", resp.Source)
	}
	if len(resp.Slots) != 1 {
		t.Fatalf("expected 1 cover slot, got %d", len(resp.Slots))
	}
	if got, _ := resp.Slots[0]["layout"].(string); got != "" {
		t.Fatalf("expected empty cover layout, got %q", got)
	}
}
