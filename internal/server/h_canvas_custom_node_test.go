package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestCanvasCustomNodeDesignValidationAndSanitization(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		// Return 10 fields (exceeding 8), aliased kinds, duplicate keys, invalid select value & empty select options.
		reply := `{
			"title": "  五端构图拆解器  ",
			"icon": "",
			"description": "将壁纸主题按五端比例拆解为独立提示词",
			"runtime": "AI_TEXT",
			"outputKind": "params",
			"fields": [
				{"key": "count", "label": "设备数量", "kind": "integer", "value": "5"},
				{"key": "count", "label": "重复键测试", "kind": "text", "value": "dup"},
				{"key": "keepClean", "label": "锁屏留白", "kind": "boolean", "value": "true"},
				{"key": "tone", "label": "风格倾向", "kind": "select", "options": ["柔和", "高饱和"], "value": "不存在的选项"},
				{"key": "emptySel", "label": "空选项降级", "kind": "select", "options": [], "value": "默认文本"},
				{"key": "f6", "label": "字段6", "kind": "textarea", "value": "abc"},
				{"key": "f7", "label": "字段7", "kind": "text", "value": "7"},
				{"key": "f8", "label": "字段8", "kind": "text", "value": "8"},
				{"key": "f9", "label": "超出限制9", "kind": "text", "value": "9"},
				{"key": "f10", "label": "超出限制10", "kind": "text", "value": "10"}
			],
			"promptTemplate": "基于 {{input}} 拆解 {{count}} 条提示词，风格 {{tone}}"
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	t.Cleanup(mockLLM.Close)

	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockcn",
			Name:    "MockCN",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "cn-txt", Label: "CN Txt", Kind: "text"}},
		})
		return nil
	}); err != nil {
		t.Fatalf("settings update: %v", err)
	}
	_ = secrets.Set("provider:mockcn", "sk-cn")

	h := srv.Handler()

	// Empty instruction -> 400
	rrEmpty := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/custom-node/design", map[string]any{
		"instruction": "   ",
	})
	if rrEmpty.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty instruction, got %d body=%s", rrEmpty.Code, rrEmpty.Body.String())
	}

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/custom-node/design", map[string]any{
		"instruction": "帮我做一个拆解五端壁纸构图参数的节点",
		"context":     "当前画布已有壁纸主题参数节点",
		"model":       "mockcn:cn-txt",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("design status=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK       bool           `json:"ok"`
		Fallback bool           `json:"fallback"`
		Spec     CustomNodeSpec `json:"spec"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.OK || resp.Fallback {
		t.Fatalf("expected ok non-fallback response, got %+v", resp)
	}
	if resp.Spec.Title != "五端构图拆解器" || resp.Spec.Icon != "✨" {
		t.Fatalf("unexpected title/icon: %+v", resp.Spec)
	}
	if resp.Spec.Runtime != "ai_text" || resp.Spec.OutputKind != "parameters" {
		t.Fatalf("unexpected runtime/outputKind: runtime=%q outputKind=%q", resp.Spec.Runtime, resp.Spec.OutputKind)
	}
	if len(resp.Spec.Fields) != 8 {
		t.Fatalf("expected fields clamped to 8, got %d", len(resp.Spec.Fields))
	}
	if resp.Spec.Fields[0].Kind != "number" || resp.Spec.Fields[0].Value != float64(5) {
		t.Fatalf("expected field[0] normalized to number=5, got %+v", resp.Spec.Fields[0])
	}
	if resp.Spec.Fields[1].Key == resp.Spec.Fields[0].Key {
		t.Fatalf("expected duplicate key deduplicated, got %q and %q", resp.Spec.Fields[0].Key, resp.Spec.Fields[1].Key)
	}
	if resp.Spec.Fields[2].Kind != "toggle" || resp.Spec.Fields[2].Value != true {
		t.Fatalf("expected field[2] normalized to toggle=true, got %+v", resp.Spec.Fields[2])
	}
	if resp.Spec.Fields[3].Kind != "select" || resp.Spec.Fields[3].Value != "柔和" {
		t.Fatalf("expected invalid select value snapped to options[0], got %+v", resp.Spec.Fields[3])
	}
	if resp.Spec.Fields[4].Kind != "text" {
		t.Fatalf("expected empty-options select downgraded to text, got %+v", resp.Spec.Fields[4])
	}
	if resp.Spec.PromptTemplate == "" {
		t.Fatalf("expected non-empty promptTemplate")
	}
}

func TestCanvasCustomNodeDesignFallbackWhenOfflineOrInvalidJSON(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	cases := []struct {
		name           string
		instruction    string
		wantRuntime    string
		wantOutputKind string
	}{
		{
			name:           "parameters_intent",
			instruction:    "拆解五端壁纸构图参数与比例",
			wantRuntime:    "ai_text",
			wantOutputKind: "parameters",
		},
		{
			name:           "copy_intent",
			instruction:    "生成小红书爆款标题与种草文案标签",
			wantRuntime:    "ai_text",
			wantOutputKind: "copy",
		},
		{
			name:           "report_intent",
			instruction:    "电商卖点质检官，检查文案风险并打分",
			wantRuntime:    "ai_text",
			wantOutputKind: "report",
		},
		{
			name:           "template_intent",
			instruction:    "零成本模板拼接提示词前缀和后缀",
			wantRuntime:    "template",
			wantOutputKind: "parameters",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/custom-node/design", map[string]any{
				"instruction": tc.instruction,
			})
			if rr.Code != http.StatusOK {
				t.Fatalf("expected 200 fallback, got %d body=%s", rr.Code, rr.Body.String())
			}
			var out struct {
				OK             bool           `json:"ok"`
				Fallback       bool           `json:"fallback"`
				FallbackReason string         `json:"fallbackReason"`
				Spec           CustomNodeSpec `json:"spec"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if !out.OK || !out.Fallback || out.FallbackReason == "" {
				t.Fatalf("expected ok+fallback with reason, got %+v", out)
			}
			if out.Spec.Runtime != tc.wantRuntime || out.Spec.OutputKind != tc.wantOutputKind {
				t.Fatalf("got runtime=%q outputKind=%q, want %q/%q", out.Spec.Runtime, out.Spec.OutputKind, tc.wantRuntime, tc.wantOutputKind)
			}
			if out.Spec.Title == "" || out.Spec.PromptTemplate == "" || len(out.Spec.Fields) == 0 || len(out.Spec.Fields) > 8 {
				t.Fatalf("invalid fallback spec: %+v", out.Spec)
			}
		})
	}

	// Broken JSON from LLM must also return fallback instead of failing.
	badLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "{broken json"}}},
		})
	}))
	t.Cleanup(badLLM.Close)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID: "badcn", Name: "BadCN", Kind: "openai", Purpose: "text",
			BaseURL: badLLM.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "bad-txt", Label: "Bad Txt", Kind: "text"}},
		})
		return nil
	})
	rrBad := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/custom-node/design", map[string]any{
		"instruction": "电商详情页质检审核",
		"model":       "badcn:bad-txt",
	})
	if rrBad.Code != http.StatusOK {
		t.Fatalf("expected 200 on invalid LLM JSON, got %d body=%s", rrBad.Code, rrBad.Body.String())
	}
	var badOut struct {
		OK       bool           `json:"ok"`
		Fallback bool           `json:"fallback"`
		Spec     CustomNodeSpec `json:"spec"`
	}
	_ = json.Unmarshal(rrBad.Body.Bytes(), &badOut)
	if !badOut.OK || !badOut.Fallback || badOut.Spec.Title == "" {
		t.Fatalf("expected graceful fallback on invalid JSON, got %+v", badOut)
	}
}

func TestCanvasCustomNodeRunTemplateRuntime(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 1. Copy template with {{fieldKey}} + {{input}} + numeric formatting.
	rrCopy := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/custom-node/run", map[string]any{
		"spec": map[string]any{
			"title":          "提示词拼接器",
			"icon":           "🧩",
			"description":    "零成本拼接前后缀",
			"runtime":        "template",
			"outputKind":     "copy",
			"promptTemplate": "{{prefix}} | {{ input }} | 数量={{count}} | 图数={{imageCount}} | {{suffix}}",
			"fields": []map[string]any{
				{"key": "prefix", "label": "前缀", "kind": "text", "value": "胶片质感"},
				{"key": "count", "label": "数量", "kind": "number", "value": 3},
				{"key": "suffix", "label": "后缀", "kind": "text", "value": "无文字水印"},
			},
		},
		"upstream": map[string]any{
			"prompts":    []string{"秋日银杏书房橘猫"},
			"texts":      []string{"暖阳氛围"},
			"imageCount": 2,
		},
	})
	if rrCopy.Code != http.StatusOK {
		t.Fatalf("template copy run status=%d body=%s", rrCopy.Code, rrCopy.Body.String())
	}
	var outCopy struct {
		OK      bool            `json:"ok"`
		Text    string          `json:"text"`
		Rows    []CustomNodeRow `json:"rows"`
		Runtime string          `json:"runtime"`
	}
	if err := json.Unmarshal(rrCopy.Body.Bytes(), &outCopy); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !outCopy.OK || outCopy.Runtime != "template" {
		t.Fatalf("unexpected template run result: %+v", outCopy)
	}
	wantText := "胶片质感 | 秋日银杏书房橘猫\n暖阳氛围 | 数量=3 | 图数=2 | 无文字水印"
	if outCopy.Text != wantText {
		t.Fatalf("rendered text = %q, want %q", outCopy.Text, wantText)
	}
	if len(outCopy.Rows) != 0 {
		t.Fatalf("expected 0 rows for copy template, got %+v", outCopy.Rows)
	}

	// 2. Parameters template extracting ratio | fileName | prompt lines.
	rrParams := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/custom-node/run", map[string]any{
		"spec": map[string]any{
			"title":      "五端模板拆解",
			"runtime":    "template",
			"outputKind": "parameters",
			"promptTemplate": strings.Join([]string{
				"16:9 | 01_PC_Desktop | {{input}}，台式宽屏全景构图，{{mood}}",
				"9:16 | 04_Phone_Lock | {{input}}，手机竖屏顶部留白，{{mood}}",
				"4:5 | 05_Watch_Face | {{input}}，手表微距极简构图，{{mood}}",
			}, "\n"),
			"fields": []map[string]any{
				{"key": "mood", "label": "氛围", "kind": "text", "value": "纯净无文字"},
			},
		},
		"upstream": map[string]any{
			"prompts": []string{"雨夜赛博街角咖啡店"},
		},
	})
	if rrParams.Code != http.StatusOK {
		t.Fatalf("template params run status=%d body=%s", rrParams.Code, rrParams.Body.String())
	}
	var outParams struct {
		OK      bool            `json:"ok"`
		Text    string          `json:"text"`
		Rows    []CustomNodeRow `json:"rows"`
		Runtime string          `json:"runtime"`
	}
	_ = json.Unmarshal(rrParams.Body.Bytes(), &outParams)
	if !outParams.OK || outParams.Runtime != "template" || len(outParams.Rows) != 3 {
		t.Fatalf("expected 3 parsed parameter rows, got %+v", outParams)
	}
	if outParams.Rows[0].Ratio != "16:9" || outParams.Rows[0].FileName != "01_PC_Desktop" || !strings.Contains(outParams.Rows[0].Prompt, "雨夜赛博街角咖啡店") {
		t.Fatalf("unexpected row[0]: %+v", outParams.Rows[0])
	}
	if outParams.Rows[1].Ratio != "9:16" || outParams.Rows[1].FileName != "04_Phone_Lock" {
		t.Fatalf("unexpected row[1]: %+v", outParams.Rows[1])
	}
	if outParams.Rows[2].Ratio != "4:5" || outParams.Rows[2].FileName != "05_Watch_Face" {
		t.Fatalf("unexpected row[2]: %+v", outParams.Rows[2])
	}
}

func TestCanvasCustomNodeRunAITextAndRowExtraction(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	var mode atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reply string
		switch mode.Load() {
		case 1:
			// Fenced JSON response for outputKind="parameters".
			reply = "```json\n{\n  \"text\": \"已拆解 2 端构图参数\",\n  \"rows\": [\n    {\"prompt\": \"秋日橘猫书房16:9全景延展\", \"ratio\": \"16:9\", \"fileName\": \"01_PC_16x9\", \"note\": \"桌面\"},\n    {\"prompt\": \"秋日橘猫书房9:16锁屏顶部留白\", \"ratio\": \"9:16\", \"fileName\": \"04_Phone_9x16\", \"note\": \"手机\"}\n  ]\n}\n```"
		case 2:
			// Plain numbered lines fallback when LLM ignores JSON format.
			reply = "1. 清晨窗边手冲咖啡暖阳全景\n2. 午后木桌翻开的笔记本与拿铁特写\n3. 傍晚书店橱窗暖灯雨景"
		default:
			reply = "【质检结论】整体卖点清晰，建议首图标题精简至 12 字以内。"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	t.Cleanup(mockLLM.Close)

	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID: "mockcnrun", Name: "MockCNRun", Kind: "openai", Purpose: "text",
			BaseURL: mockLLM.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "run-txt", Label: "Run Txt", Kind: "text"}},
		})
		return nil
	})
	_ = secrets.Set("provider:mockcnrun", "sk-run")

	h := srv.Handler()

	// 1. Fenced JSON parameters extraction
	mode.Store(1)
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/custom-node/run", map[string]any{
		"model": "mockcnrun:run-txt",
		"spec": map[string]any{
			"title":          "五端拆解",
			"runtime":        "ai_text",
			"outputKind":     "parameters",
			"promptTemplate": "拆解 {{input}}",
		},
		"upstream": map[string]any{"prompts": []string{"秋日橘猫书房"}},
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("ai_text fenced JSON status=%d body=%s", rr1.Code, rr1.Body.String())
	}
	var out1 struct {
		OK      bool            `json:"ok"`
		Text    string          `json:"text"`
		Rows    []CustomNodeRow `json:"rows"`
		Runtime string          `json:"runtime"`
	}
	_ = json.Unmarshal(rr1.Body.Bytes(), &out1)
	if !out1.OK || out1.Runtime != "ai_text" || len(out1.Rows) != 2 || out1.Rows[0].FileName != "01_PC_16x9" || out1.Rows[1].Ratio != "9:16" {
		t.Fatalf("unexpected fenced JSON result: %+v", out1)
	}

	// 2. Plain text line-split fallback for outputKind="parameters"
	mode.Store(2)
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/custom-node/run", map[string]any{
		"model": "mockcnrun:run-txt",
		"spec": map[string]any{
			"title":          "分镜扩写",
			"runtime":        "ai_text",
			"outputKind":     "parameters",
			"promptTemplate": "扩写 {{input}}",
		},
		"upstream": map[string]any{"prompts": []string{"手冲咖啡日常"}},
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("ai_text plain-line status=%d body=%s", rr2.Code, rr2.Body.String())
	}
	var out2 struct {
		OK   bool            `json:"ok"`
		Rows []CustomNodeRow `json:"rows"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &out2)
	if !out2.OK || len(out2.Rows) != 3 || out2.Rows[0].Prompt != "清晨窗边手冲咖啡暖阳全景" {
		t.Fatalf("expected 3 line-split rows, got %+v", out2)
	}

	// 3. Report mode
	mode.Store(3)
	rr3 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/custom-node/run", map[string]any{
		"model": "mockcnrun:run-txt",
		"spec": map[string]any{
			"title":          "卖点质检官",
			"runtime":        "ai_text",
			"outputKind":     "report",
			"promptTemplate": "检查 {{input}}",
		},
		"upstream": map[string]any{"texts": []string{"超好用咖啡机"}},
	})
	if rr3.Code != http.StatusOK {
		t.Fatalf("ai_text report status=%d body=%s", rr3.Code, rr3.Body.String())
	}
	var out3 struct {
		OK   bool            `json:"ok"`
		Text string          `json:"text"`
		Rows []CustomNodeRow `json:"rows"`
	}
	_ = json.Unmarshal(rr3.Body.Bytes(), &out3)
	if !out3.OK || !strings.Contains(out3.Text, "质检结论") || len(out3.Rows) != 0 {
		t.Fatalf("unexpected report result: %+v", out3)
	}
}

func TestCanvasCustomNodeDocCRUD(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	specPayload := map[string]any{
		"title":          "电商卖点质检官",
		"icon":           "🔎",
		"description":    "检查电商主图卖点与合规风险",
		"runtime":        "ai_text",
		"outputKind":     "report",
		"fields":         []map[string]any{{"key": "strict", "label": "严格模式", "kind": "toggle", "value": true}},
		"promptTemplate": "请检查 {{input}}（严格={{strict}}）",
	}

	// 1. Create
	rrPut := doReq(t, h, srv.Token, http.MethodPut, "/api/docs/canvas_custom_node/new", map[string]any{
		"name": "电商卖点质检官",
		"data": specPayload,
	})
	if rrPut.Code != http.StatusOK {
		t.Fatalf("PUT create status=%d body=%s", rrPut.Code, rrPut.Body.String())
	}
	var putResp struct {
		Doc struct {
			ID   string          `json:"id"`
			Kind string          `json:"kind"`
			Name string          `json:"name"`
			Data json.RawMessage `json:"data"`
		} `json:"doc"`
	}
	if err := json.Unmarshal(rrPut.Body.Bytes(), &putResp); err != nil {
		t.Fatalf("unmarshal put: %v", err)
	}
	if putResp.Doc.ID == "" || putResp.Doc.Kind != "canvas_custom_node" || putResp.Doc.Name != "电商卖点质检官" {
		t.Fatalf("unexpected created doc: %+v", putResp.Doc)
	}

	// 2. List
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas_custom_node", nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("GET list status=%d body=%s", rrList.Code, rrList.Body.String())
	}
	var listResp struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rrList.Body.Bytes(), &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].ID != putResp.Doc.ID {
		t.Fatalf("expected 1 saved custom node, got %+v", listResp.Items)
	}

	// 3. Get + Update
	rrGet := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas_custom_node/"+putResp.Doc.ID, nil)
	if rrGet.Code != http.StatusOK || !strings.Contains(rrGet.Body.String(), "电商卖点质检官") {
		t.Fatalf("GET single failed: %d %s", rrGet.Code, rrGet.Body.String())
	}
	rrUpd := doReq(t, h, srv.Token, http.MethodPut, "/api/docs/canvas_custom_node/"+putResp.Doc.ID, map[string]any{
		"name": "电商卖点质检官 v2",
		"data": specPayload,
	})
	if rrUpd.Code != http.StatusOK || !strings.Contains(rrUpd.Body.String(), "电商卖点质检官 v2") {
		t.Fatalf("PUT update failed: %d %s", rrUpd.Code, rrUpd.Body.String())
	}

	// 4. Delete
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/docs/canvas_custom_node/"+putResp.Doc.ID, nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("DELETE failed: %d %s", rrDel.Code, rrDel.Body.String())
	}
	rrAfter := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/canvas_custom_node", nil)
	var afterResp struct {
		Items []any `json:"items"`
	}
	_ = json.Unmarshal(rrAfter.Body.Bytes(), &afterResp)
	if len(afterResp.Items) != 0 {
		t.Fatalf("expected 0 items after delete, got %d", len(afterResp.Items))
	}
}

func TestBuiltinTemplateWallpaperSuite(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// Verify listed in GET /api/docs/template builtin array
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/template", nil)
	if rrList.Code != http.StatusOK || !strings.Contains(rrList.Body.String(), "tpl_wallpaper_suite") {
		t.Fatalf("expected tpl_wallpaper_suite in template list: %d %s", rrList.Code, rrList.Body.String())
	}

	// Verify GET /api/docs/template/tpl_wallpaper_suite
	rrGet := doReq(t, h, srv.Token, http.MethodGet, "/api/docs/template/tpl_wallpaper_suite", nil)
	if rrGet.Code != http.StatusOK {
		t.Fatalf("GET tpl_wallpaper_suite failed: %d %s", rrGet.Code, rrGet.Body.String())
	}
	var docWrap struct {
		Doc struct {
			ID   string          `json:"id"`
			Data json.RawMessage `json:"data"`
		} `json:"doc"`
	}
	if err := json.Unmarshal(rrGet.Body.Bytes(), &docWrap); err != nil {
		t.Fatalf("unmarshal wrapper: %v", err)
	}
	var tpl workflowTemplate
	if err := json.Unmarshal(docWrap.Doc.Data, &tpl); err != nil {
		t.Fatalf("unmarshal template: %v", err)
	}
	if tpl.ID != "tpl_wallpaper_suite" || len(tpl.Nodes) != 6 {
		t.Fatalf("expected 6 nodes in tpl_wallpaper_suite, got id=%q nodes=%d", tpl.ID, len(tpl.Nodes))
	}

	byID := map[string]map[string]any{}
	for _, nr := range tpl.Nodes {
		nm, _ := nr.(map[string]any)
		byID[asString(nm["id"])] = nm
	}

	// Check each required node & property
	if pd := byID["params_draft"]; pd == nil || asString(pd["type"]) != "parameters" {
		t.Fatalf("missing params_draft parameters node: %+v", pd)
	}
	if od := byID["out_draft"]; od == nil || asString(od["type"]) != "output" || asString(od["resolution"]) != "1k" || asIntCount(od["repeat"], 0) != 2 {
		t.Fatalf("unexpected out_draft: %+v", od)
	}
	if rm := byID["ref_master"]; rm == nil || asString(rm["type"]) != "reference" || asString(rm["defaultRole"]) != "垫图重绘" {
		t.Fatalf("unexpected ref_master: %+v", rm)
	}
	ps := byID["params_suite"]
	if ps == nil || asString(ps["type"]) != "parameters" || asString(ps["mode"]) != "zip" {
		t.Fatalf("unexpected params_suite: %+v", ps)
	}
	psFields, _ := ps["fields"].(map[string]any)
	ratios, _ := toNonEmptyStringSlice(psFields["ratio"])
	prompts, _ := toNonEmptyStringSlice(psFields["prompt"])
	fileNames, _ := toNonEmptyStringSlice(psFields["fileName"])
	wantRatios := []string{"16:9", "3:2", "4:3", "9:16", "4:5"}
	if len(prompts) != 5 || len(fileNames) != 5 || len(ratios) != 5 {
		t.Fatalf("expected 5 prompts/ratios/fileNames, got prompts=%d ratios=%v fileNames=%v", len(prompts), ratios, fileNames)
	}
	for i, wr := range wantRatios {
		if ratios[i] != wr {
			t.Fatalf("ratio[%d]=%q, want %q", i, ratios[i], wr)
		}
	}
	if os := byID["out_suite"]; os == nil || asString(os["type"]) != "output" || asString(os["resolution"]) != "2k" || asIntCount(os["repeat"], 0) != 1 {
		t.Fatalf("unexpected out_suite: %+v", os)
	}
	if mk := byID["mockup1"]; mk == nil || asString(mk["type"]) != "device_mockup" || asString(mk["aspect"]) != "4:3" || asString(mk["backdrop"]) != "auto" {
		t.Fatalf("unexpected mockup1: %+v", mk)
	}

	// Verify all edges are valid v2 edges and cover the 6-node chain.
	edgeSet := map[string]bool{}
	for _, er := range tpl.Edges {
		em, _ := er.(map[string]any)
		f, to := asString(em["from"]), asString(em["to"])
		if !isValidCanvasV2Edge(asString(byID[f]["type"]), asString(byID[to]["type"])) {
			t.Fatalf("illegal edge in tpl_wallpaper_suite: %s(%s) -> %s(%s)", f, byID[f]["type"], to, byID[to]["type"])
		}
		edgeSet[f+"->"+to] = true
	}
	for _, must := range []string{
		"params_draft->out_draft",
		"out_draft->ref_master",
		"ref_master->out_suite",
		"params_suite->out_suite",
		"out_suite->mockup1",
	} {
		if !edgeSet[must] {
			t.Fatalf("missing required edge %q in tpl_wallpaper_suite, got %v", must, edgeSet)
		}
	}
}

func TestCanvasArchitectWallpaperSuiteClassificationAndFill(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 1. Deterministic preset classification via usePresetRouter=true (even completely offline!).
	rrRoute := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"usePresetRouter": true,
		"messages":        []map[string]any{{"role": "user", "content": "帮我做一套秋日橘猫书房的五端壁纸五件套"}},
	})
	if rrRoute.Code != http.StatusOK {
		t.Fatalf("route status=%d body=%s", rrRoute.Code, rrRoute.Body.String())
	}
	var routeResp map[string]any
	_ = json.Unmarshal(rrRoute.Body.Bytes(), &routeResp)
	rp, _ := routeResp["routedPreset"].(map[string]any)
	if routeResp["source"] != "preset_router" || rp == nil || asString(rp["presetId"]) != "wallpaper_suite" {
		t.Fatalf("expected deterministic wallpaper_suite preset route, got %+v", routeResp)
	}
	cfg, _ := rp["config"].(map[string]any)
	if asIntCount(cfg["pageCount"], 0) != 1 || asIntCount(cfg["characterCount"], -1) != 0 || asString(cfg["ratio"]) != "16:9" {
		t.Fatalf("unexpected wallpaper_suite config (must keep pageCount=1 for same-image master draft): %+v", cfg)
	}

	// 2. Direct /api/canvas/architect/fill for wallpaper_suite (must return strictly 1 master draft, never 5 separate themes!)
	rrFill := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect/fill", map[string]any{
		"presetId": "wallpaper_suite",
		"topic":    "极简北欧雪山晨雾湖面",
	})
	if rrFill.Code != http.StatusOK {
		t.Fatalf("fill status=%d body=%s", rrFill.Code, rrFill.Body.String())
	}
	var fillResp struct {
		OK   bool                 `json:"ok"`
		Fill canvasSlotFillResult `json:"fill"`
	}
	_ = json.Unmarshal(rrFill.Body.Bytes(), &fillResp)
	if !fillResp.OK || len(fillResp.Fill.Pages) != 1 || len(fillResp.Fill.Characters) != 0 {
		t.Fatalf("expected strictly 1 master draft page and 0 characters for wallpaper_suite fill, got %+v", fillResp)
	}
	if fillResp.Fill.Pages[0].Layout != "" || !strings.Contains(fillResp.Fill.Pages[0].Topic, "雪山") {
		t.Fatalf("unexpected wallpaper_suite single draft page: %+v", fillResp.Fill.Pages[0])
	}

	// 3. Deterministic routing + 4-page slot fill for separate image_fission workflow (#997)
	rrFissionRoute := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"usePresetRouter": true,
		"messages":        []map[string]any{{"role": "user", "content": "帮我做图片裂变，把这张橘猫裂变成四季不同场景"}},
	})
	if rrFissionRoute.Code != http.StatusOK {
		t.Fatalf("fission route status=%d body=%s", rrFissionRoute.Code, rrFissionRoute.Body.String())
	}
	var fissionRouteResp map[string]any
	_ = json.Unmarshal(rrFissionRoute.Body.Bytes(), &fissionRouteResp)
	frp, _ := fissionRouteResp["routedPreset"].(map[string]any)
	if fissionRouteResp["source"] != "preset_router" || frp == nil || asString(frp["presetId"]) != "image_fission" {
		t.Fatalf("expected deterministic image_fission preset route, got %+v", fissionRouteResp)
	}
	rrFissionFill := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect/fill", map[string]any{
		"presetId":  "image_fission",
		"topic":     "四季光影裂变",
		"pageCount": 4,
	})
	if rrFissionFill.Code != http.StatusOK {
		t.Fatalf("fission fill status=%d body=%s", rrFissionFill.Code, rrFissionFill.Body.String())
	}
	var fissionFillResp struct {
		OK   bool                 `json:"ok"`
		Fill canvasSlotFillResult `json:"fill"`
	}
	_ = json.Unmarshal(rrFissionFill.Body.Bytes(), &fissionFillResp)
	if !fissionFillResp.OK || len(fissionFillResp.Fill.Pages) != 4 || len(fissionFillResp.Fill.Characters) != 0 {
		t.Fatalf("expected 4 derivative pages and 0 characters for image_fission fill, got %+v", fissionFillResp)
	}

	// 3. Offline local architect fallback (usePresetRouter=false) also yields 6-node wallpaper suite with device_mockup
	rrLocal := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"messages": []map[string]any{{"role": "user", "content": "帮我做一套雨夜赛博咖啡馆的五端壁纸五件套"}},
	})
	if rrLocal.Code != http.StatusOK {
		t.Fatalf("local fallback status=%d body=%s", rrLocal.Code, rrLocal.Body.String())
	}
	var localResp struct {
		Status   string                   `json:"status"`
		Proposal *canvasArchitectProposal `json:"proposal"`
	}
	_ = json.Unmarshal(rrLocal.Body.Bytes(), &localResp)
	if localResp.Status != "ready" || localResp.Proposal == nil || len(localResp.Proposal.Nodes) != 6 {
		t.Fatalf("expected 6-node local wallpaper proposal, got %+v", localResp)
	}
	hasMockup := false
	for _, nr := range localResp.Proposal.Nodes {
		if nm, ok := nr.(map[string]any); ok && asString(nm["type"]) == "device_mockup" {
			hasMockup = true
		}
	}
	if !hasMockup {
		t.Fatalf("expected device_mockup node in local wallpaper proposal: %+v", localResp.Proposal.Nodes)
	}
}

func TestCanvasArchitectPreservesDeviceMockupAndCustomNode(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	// System prompt must document both generic node types.
	sysPrompt := srv.buildCanvasArchitectSystemPrompt(t.Context(), 1, nil)
	if !strings.Contains(sysPrompt, "device_mockup") || !strings.Contains(sysPrompt, "custom_node") {
		t.Fatalf("expected architect system prompt to document device_mockup and custom_node")
	}

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := `{
			"status": "ready",
			"reply": "已为你搭建包含 AI 构图拆解自定义节点与多设备样机打包的定制工作流！",
			"proposal": {
				"title": "自定义五端壁纸质检流",
				"workflowType": "custom_graph",
				"nodes": [
					{"id": "params1", "type": "parameters", "mode": "cartesian", "fieldOrder": ["prompt", "style1", "ratio", "mode"], "fields": {"prompt": ["夏日云海列车"], "style1": ["FA-002"], "ratio": ["16:9"], "mode": ["pure-image"]}},
					{"id": "custom1", "type": "custom_node", "title": "五端构图拆解器", "icon": "🎛️", "description": "拆解五端构图与比例", "runtime": "ai_text", "outputKind": "parameters", "fields": [{"key": "count", "label": "端数", "kind": "number", "value": 5}], "promptTemplate": "请拆解 {{input}} 为 {{count}} 端壁纸提示词"},
					{"id": "out1", "type": "output", "mode": "cartesian", "repeat": 1, "resolution": "2k"},
					{"id": "mockup1", "type": "device_mockup", "title": "多设备样机首图", "packPreset": "classic", "resolutionTier": "2k", "aspect": "3:4", "backdrop": "dark"},
					{"id": "copy1", "type": "copy", "title": "小红书配文", "platform": "xiaohongshu", "tone": "干货种草"},
					{"id": "post1", "type": "post", "title": "小红书笔记", "platform": "xiaohongshu"}
				],
				"edges": [
					{"from": "params1", "to": "custom1"},
					{"from": "custom1", "to": "out1"},
					{"from": "custom1", "to": "copy1"},
					{"from": "out1", "to": "mockup1"},
					{"from": "mockup1", "to": "post1"},
					{"from": "copy1", "to": "post1"}
				]
			}
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	t.Cleanup(mockLLM.Close)

	_, _ = settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID: "mockarch996", Name: "MockArch996", Kind: "openai", Purpose: "text",
			BaseURL: mockLLM.URL + "/v1", Enabled: true,
			Models: []settings.Model{{ID: "arch996-txt", Label: "Arch996 Txt", Kind: "text"}},
		})
		return nil
	})
	_ = secrets.Set("provider:mockarch996", "sk-arch996")

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"modelRef": "mockarch996:arch996-txt",
		"messages": []map[string]any{
			{"role": "user", "content": "帮我加一个自定义构图拆解步骤，出图后再用多设备样机打包并发布小红书"},
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("architect status=%d body=%s", rr.Code, rr.Body.String())
	}
	var out struct {
		Status   string                   `json:"status"`
		Proposal *canvasArchitectProposal `json:"proposal"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.Status != "ready" || out.Proposal == nil || len(out.Proposal.Nodes) != 6 {
		t.Fatalf("expected 6 preserved nodes, got %+v", out)
	}

	byID := map[string]map[string]any{}
	for _, nr := range out.Proposal.Nodes {
		nm, _ := nr.(map[string]any)
		byID[asString(nm["id"])] = nm
	}
	cn := byID["custom1"]
	if cn == nil || asString(cn["type"]) != "custom_node" || asString(cn["runtime"]) != "ai_text" || asString(cn["outputKind"]) != "parameters" {
		t.Fatalf("expected custom_node preserved with schema fields, got %+v", cn)
	}
	if fields, ok := cn["fields"].([]any); !ok || len(fields) != 1 {
		t.Fatalf("expected custom_node.fields preserved, got %+v", cn["fields"])
	}
	mk := byID["mockup1"]
	if mk == nil || asString(mk["type"]) != "device_mockup" || asString(mk["aspect"]) != "3:4" || asString(mk["backdrop"]) != "dark" {
		t.Fatalf("expected device_mockup preserved, got %+v", mk)
	}

	edgeSet := map[string]bool{}
	for _, er := range out.Proposal.Edges {
		em, _ := er.(map[string]any)
		edgeSet[asString(em["from"])+"->"+asString(em["to"])] = true
	}
	for _, must := range []string{
		"params1->custom1",
		"custom1->out1",
		"custom1->copy1",
		"out1->mockup1",
		"mockup1->post1",
		"copy1->post1",
	} {
		if !edgeSet[must] {
			t.Fatalf("expected preserved edge %q, got %v", must, edgeSet)
		}
	}

	// Verify left-to-right column progression
	pX, _ := asCoordFloat(byID["params1"]["x"])
	cX, _ := asCoordFloat(byID["custom1"]["x"])
	oX, _ := asCoordFloat(byID["out1"]["x"])
	mX, _ := asCoordFloat(byID["mockup1"]["x"])
	postX, _ := asCoordFloat(byID["post1"]["x"])
	if !(pX < cX && cX < oX && oX < mX && mX < postX) {
		t.Fatalf("expected left-to-right layout pX=%v cX=%v oX=%v mX=%v postX=%v", pX, cX, oX, mX, postX)
	}
}
