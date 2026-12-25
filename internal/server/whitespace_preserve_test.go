package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRestoreSourceLineWhitespace_TwoBranchDiagrams(t *testing.T) {
	rawInput := `      走在前面
    ↙      ↓        ↘
  描述事物  被人拿来当标准  沿用成规矩
     ↓         ↓          ↓
   在前的     先例       惯例


      拉回
    ↙      ↘
 身体拉回   话被拉回
    ↓         ↓
  缩回      撤回`

	if !hasIntentionalHorizontalSpacing(rawInput) {
		t.Fatalf("expected rawInput to be detected as having intentional horizontal spacing")
	}

	// Leading blank lines stripped, first line's leading spaces preserved!
	trimmed := trimOuterBlankLines("\n\n" + rawInput + "\n\n")
	if trimmed != rawInput {
		t.Fatalf("trimOuterBlankLines altered aligned diagram:\ngot:\n%q\nwant:\n%q", trimmed, rawInput)
	}

	// Simulate an LLM collapsing all indentation & multi-spaces in Slide 1 and Slide 2
	collapsed1 := "走在前面\n↙ ↓ ↘\n描述事物 被人拿来当标准 沿用成规矩\n↓ ↓ ↓\n在前的 先例 惯例"
	collapsed2 := "拉回\n↙ ↘\n身体拉回 话被拉回\n↓ ↓\n缩回 撤回"

	want1 := `      走在前面
    ↙      ↓        ↘
  描述事物  被人拿来当标准  沿用成规矩
     ↓         ↓          ↓
   在前的     先例       惯例`
	want2 := `      拉回
    ↙      ↘
 身体拉回   话被拉回
    ↓         ↓
  缩回      撤回`

	got1 := restoreSourceLineWhitespace(rawInput, collapsed1)
	if got1 != want1 {
		t.Fatalf("slide 1 mismatch:\ngot:\n%q\nwant:\n%q", got1, want1)
	}
	got2 := restoreSourceLineWhitespace(rawInput, collapsed2)
	if got2 != want2 {
		t.Fatalf("slide 2 mismatch:\ngot:\n%q\nwant:\n%q", got2, want2)
	}
}

func TestRestoreSourceLineWhitespace_SameArrowLinesInDifferentBlocks(t *testing.T) {
	raw := "    上\n  ↓   ↓\n 左A   右A\n\n       下\n     ↓     ↓\n   左B     右B"
	slide2Collapsed := "下\n↓ ↓\n左B 右B"
	want2 := "       下\n     ↓     ↓\n   左B     右B"
	got2 := restoreSourceLineWhitespace(raw, slide2Collapsed)
	if got2 != want2 {
		t.Fatalf("identical arrow line should anchor to block 2:\ngot:\n%q\nwant:\n%q", got2, want2)
	}
}

func TestRestoreSourceLineWhitespace_NormalProseUntouched(t *testing.T) {
	raw := "帮我画一套夏日咖啡馆手绘插画\n分成3张介绍手冲步骤"
	if hasIntentionalHorizontalSpacing(raw) {
		t.Fatalf("normal prose should not trigger intentional horizontal spacing")
	}
	planned := "第1张：磨豆与闻香"
	if got := restoreSourceLineWhitespace(raw, planned); got != planned {
		t.Fatalf("normal prose modified: got %q want %q", got, planned)
	}
}

func TestStudioChatPlanPreservesDiagramWhitespace(t *testing.T) {
	rawDiagram := "      走在前面\n    ↙      ↓        ↘\n  描述事物  被人拿来当标准  沿用成规矩\n     ↓         ↓          ↓\n   在前的     先例       惯例\n\n\n      拉回\n    ↙      ↘\n 身体拉回   话被拉回\n    ↓         ↓\n  缩回      撤回"

	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Simulate an upstream LLM collapsing every space in both storyboard slides
		planJSON := `{"intent":"multi","kind":"multi","reply":"已拆分为 2 张词根结构分镜","common":{"style1":"FA-001","mode":"graphic-text","ratio":"3:4"},"items":[{"index":1,"role":"body","title":"走在前面","subject":"走在前面\n↙ ↓ ↘\n描述事物 被人拿来当标准 沿用成规矩\n↓ ↓ ↓\n在前的 先例 惯例"},{"index":2,"role":"body","title":"拉回","subject":"拉回\n↙ ↘\n身体拉回 话被拉回\n↓ ↓\n缩回 撤回"}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": planJSON}},
			},
		})
	}))
	defer aiSrv.Close()

	srv, _ := setupTestServer(t, "")
	rrProv := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "mockspace",
		"name":    "测试文本中转",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": aiSrv.URL + "/v1",
		"apiKey":  "sk-test",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-test", "name": "GPT Test"}},
	})
	if rrProv.Code != http.StatusOK {
		t.Fatalf("add provider failed: status=%d body=%s", rrProv.Code, rrProv.Body.String())
	}

	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/studio/chat-plan", map[string]any{
		"message":  rawDiagram,
		"modelRef": "mockspace:gpt-test",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("chat-plan status=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp chatPlanResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode chat-plan: %v", err)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(resp.Items))
	}
	want1 := "      走在前面\n    ↙      ↓        ↘\n  描述事物  被人拿来当标准  沿用成规矩\n     ↓         ↓          ↓\n   在前的     先例       惯例"
	want2 := "      拉回\n    ↙      ↘\n 身体拉回   话被拉回\n    ↓         ↓\n  缩回      撤回"
	if resp.Items[0].Subject != want1 {
		t.Fatalf("item[0].Subject lost spacing:\ngot:\n%q\nwant:\n%q", resp.Items[0].Subject, want1)
	}
	if resp.Items[1].Subject != want2 {
		t.Fatalf("item[1].Subject lost spacing:\ngot:\n%q\nwant:\n%q", resp.Items[1].Subject, want2)
	}
}
