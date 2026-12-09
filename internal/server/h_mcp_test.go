package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/mcpclient"
)

func TestMCPServersCRUDImportProbeAndArticleToolLoop(t *testing.T) {
	mcpclient.InvalidateCache("")

	// 1. Mock HTTP MCP server
	mockMCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo":      map[string]any{"name": "demo-mcp", "title": "Demo MCP", "version": "1.2.3"},
			}
		case "tools/list":
			result = map[string]any{
				"tools": []map[string]any{
					{"name": "list_projects", "description": "List all handraw-mark projects"},
				},
			}
		case "tools/call":
			result = map[string]any{
				"content": []map[string]any{{"type": "text", "text": `{"projects":["demo-proj-1"]}`}},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer mockMCP.Close()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 2. Import via standard mcpServers JSON
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/mcp/servers/import", map[string]any{
		"rawJson": `{"mcpServers":{"demo-mcp":{"url":"` + mockMCP.URL + `"}}}`,
	})
	if rrImp.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp/servers/import failed: %d %s", rrImp.Code, rrImp.Body.String())
	}

	// 3. Probe the imported MCP server
	rrProbe := doReq(t, h, srv.Token, http.MethodPost, "/api/mcp/servers/demo-mcp/probe", map[string]any{})
	if rrProbe.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp/servers/demo-mcp/probe failed: %d %s", rrProbe.Code, rrProbe.Body.String())
	}
	var probeResp struct {
		OK     bool                  `json:"ok"`
		Result mcpclient.ProbeResult `json:"result"`
	}
	if err := json.Unmarshal(rrProbe.Body.Bytes(), &probeResp); err != nil {
		t.Fatal(err)
	}
	if !probeResp.OK || len(probeResp.Result.Tools) != 1 || probeResp.Result.Tools[0].Name != "list_projects" {
		t.Fatalf("unexpected probe response: %+v", probeResp)
	}

	// 4. End-to-end article edit calling mcp:demo-mcp/list_projects
	var mu sync.Mutex
	turn := 0
	sawMCPInSystem := false
	mockText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		turn++
		cur := turn
		if len(req.Messages) > 0 {
			if sys, _ := req.Messages[0]["content"].(string); strings.Contains(sys, "mcp:demo-mcp/list_projects") {
				sawMCPInSystem = true
			}
		}
		lastMsg, _ := req.Messages[len(req.Messages)-1]["content"].(string)
		mu.Unlock()

		var reply string
		if cur == 1 {
			reply = `{"tool":"mcp:demo-mcp/list_projects","arguments":{}}`
		} else {
			if !strings.Contains(lastMsg, "demo-proj-1") {
				t.Fatalf("expected MCP tool output in turn 2, got: %s", lastMsg)
			}
			reply = "已通过 MCP 查到项目：demo-proj-1。"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	defer mockText.Close()

	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/article/vault/root", map[string]any{"dir": t.TempDir()})
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id": "mockmcp436", "name": "MockMCP436", "kind": "openai", "purpose": "text",
		"baseUrl": mockText.URL + "/v1", "apiKey": "sk-mcp436", "enabled": true,
		"models": []map[string]any{{"id": "mcp-model", "label": "MCP Model"}},
	})

	rrEdit := doReq(t, h, srv.Token, http.MethodPost, "/api/article/edit", map[string]any{
		"title":        "测试",
		"content":      "正文内容",
		"instruction":  "帮我列一下项目",
		"mode":         "advise",
		"textModelRef": "mockmcp436:mcp-model",
	})
	if rrEdit.Code != http.StatusOK {
		t.Fatalf("POST /api/article/edit failed: %d %s", rrEdit.Code, rrEdit.Body.String())
	}
	if !sawMCPInSystem {
		t.Fatalf("expected system prompt to list mcp:demo-mcp/list_projects")
	}
	var editResp struct {
		Reply         string                `json:"reply"`
		ResearchSteps []harnessResearchStep `json:"researchSteps"`
	}
	if err := json.Unmarshal(rrEdit.Body.Bytes(), &editResp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(editResp.Reply, "demo-proj-1") {
		t.Fatalf("expected MCP result in reply, got: %q", editResp.Reply)
	}
	if len(editResp.ResearchSteps) != 1 || editResp.ResearchSteps[0].Tool != "mcp_call" || !editResp.ResearchSteps[0].OK {
		t.Fatalf("expected 1 successful mcp_call step, got: %+v", editResp.ResearchSteps)
	}

	// 5. Delete MCP server
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/mcp/servers/demo-mcp", nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("DELETE /api/mcp/servers/demo-mcp failed: %d %s", rrDel.Code, rrDel.Body.String())
	}

	// 6. Test native configure_mcp tool (upsert + auto-probe + list + remove)
	out, ok, err := srv.harnessConfigureMCP(t.Context(), harnessToolCall{
		Tool:      "configure_mcp",
		Action:    "upsert",
		ID:        "auto-mcp",
		Name:      "Auto MCP",
		Transport: "http",
		URL:       mockMCP.URL,
	}, "workspace-write")
	if err != nil || !ok || !strings.Contains(out, "list_projects") {
		t.Fatalf("configure_mcp upsert failed: ok=%v err=%v out=%s", ok, err, out)
	}
	listOut, ok, err := srv.harnessConfigureMCP(t.Context(), harnessToolCall{Tool: "configure_mcp", Action: "list"}, "read-only")
	if err != nil || !ok || !strings.Contains(listOut, "auto-mcp") {
		t.Fatalf("configure_mcp list failed: ok=%v err=%v out=%s", ok, err, listOut)
	}

	// 7. Test DeepSeek native DSML XML tool call parsing
	dsml := "<｜DSML｜ calls>\n<｜DSML｜ invoke name=\"write_file\">\n<｜DSML｜ parameter name=\"path\" string=\"true\">tmp/mcp_probe.txt</｜DSML｜ parameter>\n<｜DSML｜ parameter name=\"content\" string=\"true\">{\"jsonrpc\":\"2.0\"}\n</｜DSML｜ parameter>\n</｜DSML｜ invoke>\n</｜DSML｜ calls>"
	parsed := parseHarnessToolCalls(dsml)
	if len(parsed) != 1 || parsed[0].Tool != "write_file" || parsed[0].Path != "tmp/mcp_probe.txt" || !strings.Contains(parsed[0].Content, `"jsonrpc":"2.0"`) {
		t.Fatalf("unexpected DSML parse result: %+v", parsed)
	}
}

func TestDiscoverLocalMCPServersFromCursorCodexClaude(t *testing.T) {
	home := t.TempDir()
	_ = os.MkdirAll(filepath.Join(home, ".cursor"), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".cursor", "mcp.json"), []byte(`{
		"mcpServers": {
			"cursor-http": {"url": "http://127.0.0.1:3425/mcp"}
		}
	}`), 0o644)
	_ = os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(`
[mcp_servers.handraw_mark]
command = 'E:\projectHome\handraw-mark\handraw-mark.exe'
args = ["mcp"]
`), 0o644)
	_ = os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{
		"mcpServers": {
			"claude-stdio": {"command": "npx", "args": ["-y", "demo-mcp"]}
		}
	}`), 0o644)

	found := discoverLocalMCPServersFromHome(home, "", "")
	got := map[string]discoveredMCPServer{}
	for _, it := range found {
		got[it.ID] = it
	}
	if _, ok := got["cursor-http"]; !ok || got["cursor-http"].Source != "cursor" || got["cursor-http"].Transport != "http" {
		t.Fatalf("expected cursor-http discovered, got %+v", got)
	}
	if _, ok := got["handraw_mark"]; !ok || got["handraw_mark"].Source != "codex" || len(got["handraw_mark"].Args) != 1 || got["handraw_mark"].Args[0] != "mcp" {
		t.Fatalf("expected codex handraw_mark discovered, got %+v", got)
	}
	if _, ok := got["claude-stdio"]; !ok || got["claude-stdio"].Source != "claude" {
		t.Fatalf("expected claude-stdio discovered, got %+v", got)
	}
}
