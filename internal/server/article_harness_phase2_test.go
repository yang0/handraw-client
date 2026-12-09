package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/providers"
)

func TestArticleHarnessUnifiedDiffAndApprovalBroker(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	vault := t.TempDir()
	notePath := filepath.Join(vault, "demo.md")
	if err := os.WriteFile(notePath, []byte("# 标题\n旧段落一\n保持不变\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Unified diff helper produces clear -/+ lines.
	diff := buildCompactUnifiedDiff("demo.md", "# 标题\n旧段落一\n保持不变\n", "# 标题\n新段落一\n保持不变\n", 30)
	if !strings.Contains(diff, "-旧段落一") || !strings.Contains(diff, "+新段落一") || !strings.Contains(diff, "@@") {
		t.Fatalf("unexpected unified diff:\n%s", diff)
	}

	// 2. Deny prevents disk write.
	tracker := &harnessResearchTracker{
		VaultDir:        vault,
		ToolMode:        "workspace-write",
		TraceID:         "tr_deny",
		SessionKey:      "sess_1",
		RequireApproval: true,
	}
	doneCh := make(chan string, 1)
	go func() {
		doneCh <- srv.executeSingleHarnessTool(context.Background(), harnessToolCall{
			Tool:    "write_file",
			Path:    "blocked.md",
			Content: "should not exist",
		}, tracker, 0)
	}()
	// Wait briefly for pending approval registration, then deny via HTTP endpoint.
	var pendingID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.approvalBroker().mu.Lock()
		for id := range srv.approvalBroker().pending {
			pendingID = id
			break
		}
		srv.approvalBroker().mu.Unlock()
		if pendingID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatalf("expected pending approval to be registered")
	}
	rrDeny := doReq(t, h, srv.Token, "POST", "/api/article/ai-approval", map[string]any{
		"approvalId": pendingID,
		"decision":   "deny",
	})
	if rrDeny.Code != 200 {
		t.Fatalf("approval HTTP failed: %d %s", rrDeny.Code, rrDeny.Body.String())
	}
	denyOut := <-doneCh
	if !strings.Contains(denyOut, "用户拒绝执行") {
		t.Fatalf("expected deny message, got: %s", denyOut)
	}
	if _, err := os.Stat(filepath.Join(vault, "blocked.md")); !os.IsNotExist(err) {
		t.Fatalf("expected blocked.md NOT to be created after deny")
	}

	// 3. allow_session approves first edit_file and auto-approves second edit_file in same session.
	doneEdit := make(chan string, 1)
	go func() {
		doneEdit <- srv.executeSingleHarnessTool(context.Background(), harnessToolCall{
			Tool:    "edit_file",
			Path:    "demo.md",
			OldText: "旧段落一",
			NewText: "新段落一",
		}, tracker, 1)
	}()
	pendingID = ""
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.approvalBroker().mu.Lock()
		for id := range srv.approvalBroker().pending {
			pendingID = id
			break
		}
		srv.approvalBroker().mu.Unlock()
		if pendingID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatalf("expected pending approval for edit_file")
	}
	rrAllow := doReq(t, h, srv.Token, "POST", "/api/article/ai-approval", map[string]any{
		"approvalId": pendingID,
		"decision":   "allow_session",
	})
	if rrAllow.Code != 200 {
		t.Fatalf("allow_session failed: %d %s", rrAllow.Code, rrAllow.Body.String())
	}
	editOut := <-doneEdit
	if !strings.Contains(editOut, "成功替换 1 处") {
		t.Fatalf("expected edit_file success, got: %s", editOut)
	}
	lastStep := tracker.Steps[len(tracker.Steps)-1]
	if !lastStep.OK || !strings.Contains(lastStep.Diff, "-旧段落一") || !strings.Contains(lastStep.Diff, "+新段落一") {
		t.Fatalf("expected diff attached to completed step, got: %+v", lastStep)
	}

	// Second file_write in same session should NOT block for approval!
	out2 := srv.executeSingleHarnessTool(context.Background(), harnessToolCall{
		Tool:    "write_file",
		Path:    "auto_allowed.md",
		Content: "hello session",
	}, tracker, 2)
	if !strings.Contains(out2, "成功写入") {
		t.Fatalf("expected second file write in same session to auto-approve, got: %s", out2)
	}

	// 4. Context cancellation unblocks pending approval cleanly.
	ctx, cancel := context.WithCancel(context.Background())
	tracker2 := &harnessResearchTracker{
		VaultDir:        vault,
		ToolMode:        "full-access",
		TraceID:         "tr_cancel",
		SessionKey:      "sess_cancel",
		RequireApproval: true,
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	cancelOut := srv.executeSingleHarnessTool(ctx, harnessToolCall{
		Tool:    "run_command",
		Command: "echo hi",
	}, tracker2, 0)
	if !strings.Contains(cancelOut, "已取消") {
		t.Fatalf("expected cancel message, got: %s", cancelOut)
	}
}

func TestArticleHarnessCompactEndpointAndToolLoopPruning(t *testing.T) {
	// 1. In-loop tool output pruning preserves initial user prompt & last 4 messages.
	bigOut := strings.Repeat("日志内容A", 4000) // 20,000 runes
	msgs := []providers.ChatMessage{
		{Role: "user", Content: "最初的问题"},
		{Role: "assistant", Content: "step1"},
		{Role: "tool", Name: "read_file", Content: bigOut},
		{Role: "assistant", Content: "step2"},
		{Role: "tool", Name: "run_command", Content: bigOut},
		{Role: "assistant", Content: "recent1"},
		{Role: "tool", Name: "read_file", Content: "最近的工具输出必须完整保留"},
		{Role: "assistant", Content: "recent2"},
		{Role: "tool", Name: "read_file", Content: "最新一轮输出"},
	}
	compacted, pruned := compactToolLoopMessages(msgs, 12000)
	if pruned < 2 {
		t.Fatalf("expected at least 2 pruned tool outputs, got %d", pruned)
	}
	if compacted[0].Content != "最初的问题" {
		t.Fatalf("initial prompt must be preserved")
	}
	if compacted[len(compacted)-3].Content != "最近的工具输出必须完整保留" || compacted[len(compacted)-1].Content != "最新一轮输出" {
		t.Fatalf("recent tool outputs must be preserved")
	}
	if !strings.Contains(compacted[2].Content.(string), "已自动压缩较早工具输出") {
		t.Fatalf("expected older tool output to be compacted, got: %v", compacted[2].Content)
	}

	// 2. POST /api/article/compact summarizes via mock model.
	mockText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "### 摘要\n- 已确定目标受众为开发者\n- 已核查 handraw-mark MCP 共 15 个工具"}}},
		})
	}))
	defer mockText.Close()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	rrProvCmp := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "mockcmp441", "name": "MockCmp441", "kind": "openai", "purpose": "text",
		"baseUrl": mockText.URL + "/v1", "apiKey": "sk-cmp441", "enabled": true,
		"models": []map[string]any{{"id": "cmp-model", "label": "Cmp Model"}},
	})
	if rrProvCmp.Code != http.StatusOK {
		t.Fatalf("add provider cmp: %d %s", rrProvCmp.Code, rrProvCmp.Body.String())
	}
	rr := doReq(t, h, srv.Token, "POST", "/api/article/compact", map[string]any{
		"title":        "测试文章",
		"textModelRef": "mockcmp441:cmp-model",
		"history": []map[string]any{
			{"role": "user", "content": "帮我检查一下 handraw-mark 的 MCP 工具并面向开发者写一篇教程"},
			{"role": "assistant", "content": "已经检查完成，handraw-mark 提供 15 个工具，包括 capture_and_annotate 等。" + strings.Repeat("详细说明内容。", 60)},
		},
	})
	if rr.Code != 200 {
		t.Fatalf("compact failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		OK             bool   `json:"ok"`
		Summary        string `json:"summary"`
		Source         string `json:"source"`
		CompactedTurns int    `json:"compactedTurns"`
		BeforeTokens   int    `json:"beforeTokens"`
		AfterTokens    int    `json:"afterTokens"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Source != "provider" || out.CompactedTurns != 2 || !strings.Contains(out.Summary, "15 个工具") || out.BeforeTokens <= out.AfterTokens {
		t.Fatalf("unexpected compact response: %+v", out)
	}
}

func TestArticleEditStreamingAndCumulativeTokenUsage(t *testing.T) {
	var mu sync.Mutex
	turn := 0
	mockText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		turn++
		cur := turn
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if cur == 1 {
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_ls\",\"type\":\"function\",\"function\":{\"name\":\"list_files\",\"arguments\":\"{\\\"path\\\":\\\".\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":300,\"completion_tokens\":25,\"total_tokens\":325}}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"文章库里\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"有 sample.md。\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":420,\"completion_tokens\":18,\"total_tokens\":438}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer mockText.Close()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	vault := t.TempDir()
	_ = os.WriteFile(filepath.Join(vault, "sample.md"), []byte("# Sample\n"), 0o644)
	_ = doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vault})
	rrProvStr := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "mockstr439", "name": "MockStr439", "kind": "openai", "purpose": "text",
		"baseUrl": mockText.URL + "/v1", "apiKey": "sk-str439", "enabled": true,
		"models": []map[string]any{{"id": "str-model", "label": "Str Model"}},
	})
	if rrProvStr.Code != http.StatusOK {
		t.Fatalf("add provider str: %d %s", rrProvStr.Code, rrProvStr.Body.String())
	}

	rr := doReq(t, h, srv.Token, "POST", "/api/article/edit", map[string]any{
		"mode":         "advise",
		"instruction":  "列出文章库文件",
		"textModelRef": "mockstr439:str-model",
		"toolMode":     "read-only",
		"traceId":      "tr_stream_439",
	})
	if rr.Code != 200 {
		t.Fatalf("articleEdit failed: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		OK    bool              `json:"ok"`
		Reply string            `json:"reply"`
		Usage harnessTokenUsage `json:"usage"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Reply != "文章库里有 sample.md。" {
		t.Fatalf("unexpected reply: %+v", res)
	}
	if res.Usage.TotalTokens != 763 || res.Usage.InputTokens != 720 || res.Usage.OutputTokens != 43 || res.Usage.Hops != 2 {
		t.Fatalf("expected cumulative usage across 2 hops (720/43/763), got: %+v", res.Usage)
	}
}
