package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestArticleHarnessLocalToolsAndSandbox(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	vault := t.TempDir()

	// 1. write_file inside vault succeeds; traversal outside vault fails.
	rel, n, err := srv.localToolWriteFile(vault, "notes/demo.md", "# Hello\nLine two keyword-alpha\n", false)
	if err != nil {
		t.Fatalf("localToolWriteFile failed: %v", err)
	}
	if rel != "notes/demo.md" || n == 0 {
		t.Fatalf("unexpected write result: rel=%q n=%d", rel, n)
	}
	if _, _, err := srv.localToolWriteFile(vault, "../escape.txt", "bad", false); err == nil {
		t.Fatalf("expected path traversal outside vault to be rejected")
	}

	// 2. list_files finds written note.
	listOut, cnt, err := srv.localToolListFiles(vault, ".", 3)
	if err != nil || cnt < 2 || !strings.Contains(listOut, "notes/demo.md") {
		t.Fatalf("localToolListFiles unexpected: cnt=%d err=%v out=%s", cnt, err, listOut)
	}

	// 3. read_file reads line range and rejects traversal.
	readOut, lineCnt, err := srv.localToolReadFile(vault, "notes/demo.md", 1, 2)
	if err != nil || lineCnt != 2 || !strings.Contains(readOut, "keyword-alpha") {
		t.Fatalf("localToolReadFile unexpected: lines=%d err=%v out=%s", lineCnt, err, readOut)
	}
	if _, _, err := srv.localToolReadFile(vault, "../escape.txt", 1, 10); err == nil {
		t.Fatalf("expected read_file traversal to be rejected")
	}

	// 4. search_files finds keyword.
	searchOut, hits, err := srv.localToolSearchFiles(vault, "keyword-alpha", ".")
	if err != nil || hits != 1 || !strings.Contains(searchOut, "notes/demo.md:2:") {
		t.Fatalf("localToolSearchFiles unexpected: hits=%d err=%v out=%s", hits, err, searchOut)
	}

	// 5. run_command runs in vaultDir and returns stdout.
	cmdOut, exitCode, err := srv.localToolRunCommand(context.Background(), vault, "echo HANDRAW_LOCAL_TOOL_OK", 15)
	if err != nil || exitCode != 0 || !strings.Contains(cmdOut, "HANDRAW_LOCAL_TOOL_OK") {
		t.Fatalf("localToolRunCommand unexpected: exit=%d err=%v out=%s", exitCode, err, cmdOut)
	}

	// 6. parseHarnessToolCalls recognizes all new local tools.
	calls := parseHarnessToolCalls(`{"toolCalls":[{"tool":"list_files","path":"."},{"tool":"read_file","path":"notes/demo.md"},{"tool":"write_file","path":"a.txt","content":"hi"},{"tool":"run_command","command":"echo 1"}]}`)
	if len(calls) != 4 {
		t.Fatalf("expected 4 parsed local tool calls, got %d (%+v)", len(calls), calls)
	}
	if calls[3].Tool != "run_command" || calls[3].Command != "echo 1" {
		t.Fatalf("unexpected run_command call: %+v", calls[3])
	}

	// Ensure write_file append works.
	if _, _, err := srv.localToolWriteFile(vault, "notes/demo.md", "Line three\n", true); err != nil {
		t.Fatalf("append failed: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(vault, "notes", "demo.md"))
	if !strings.Contains(string(b), "Line three") {
		t.Fatalf("expected appended content, got %q", string(b))
	}
}

func TestArticleEditSelectionAdviseRunsLocalCommand(t *testing.T) {
	var mu sync.Mutex
	turn := 0
	sawToolGuide := false
	mockText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		turn++
		curTurn := turn
		if len(req.Messages) > 0 {
			if sys, _ := req.Messages[0]["content"].(string); strings.Contains(sys, "run_command") {
				sawToolGuide = true
			}
		}
		lastMsg, _ := req.Messages[len(req.Messages)-1]["content"].(string)
		mu.Unlock()

		var reply string
		switch curTurn {
		case 1:
			reply = `{"tool":"run_command","command":"echo HANDRAW_SEL_CMD_OK"}`
		default:
			if !strings.Contains(lastMsg, "HANDRAW_SEL_CMD_OK") {
				t.Fatalf("expected run_command stdout in turn 2, got: %s", lastMsg)
			}
			reply = "命令执行成功，输出为 HANDRAW_SEL_CMD_OK。"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	defer mockText.Close()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	vaultDir := t.TempDir()
	_ = doReq(t, h, srv.Token, "POST", "/api/article/vault/root", map[string]any{"dir": vaultDir})
	rrProv := doReq(t, h, srv.Token, "POST", "/api/providers", map[string]any{
		"id": "mockcmd435", "name": "MockCmd435", "kind": "openai", "purpose": "text",
		"baseUrl": mockText.URL + "/v1", "apiKey": "sk-cmd435", "enabled": true,
		"models": []map[string]any{{"id": "cmd-model", "label": "Cmd Model"}},
	})
	if rrProv.Code != http.StatusOK {
		t.Fatalf("add provider: %d %s", rrProv.Code, rrProv.Body.String())
	}

	rr := doReq(t, h, srv.Token, "POST", "/api/article/edit", map[string]any{
		"title":        "测试文章",
		"content":      "后把它的 MCP 服务配置进当前客户端。",
		"selection":    "后把它的 MCP 服务配置进",
		"instruction":  "运行一下测试命令确认本地执行可用",
		"mode":         "advise",
		"toolMode":     "full-access",
		"textModelRef": "mockcmd435:cmd-model",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/article/edit failed: %d %s", rr.Code, rr.Body.String())
	}
	if !sawToolGuide {
		t.Fatalf("expected selection advise system prompt to include run_command tool guide")
	}
	var resp struct {
		Reply         string                `json:"reply"`
		ResearchSteps []harnessResearchStep `json:"researchSteps"`
		VaultModified bool                  `json:"vaultModified"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Reply, "HANDRAW_SEL_CMD_OK") {
		t.Fatalf("expected final reply to include command output, got: %q", resp.Reply)
	}
	if len(resp.ResearchSteps) != 1 || resp.ResearchSteps[0].Tool != "run_command" || !resp.ResearchSteps[0].OK {
		t.Fatalf("expected 1 successful run_command step, got: %+v", resp.ResearchSteps)
	}
	if !resp.VaultModified {
		t.Fatalf("expected vaultModified=true after run_command")
	}
}
