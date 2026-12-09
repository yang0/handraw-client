package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestHelperMCPStdioServer acts as a minimal JSON-RPC 2.0 stdio MCP server when
// invoked by TestProbeAndCallStdio via `os.Args[0] -test.run=TestHelperMCPStdioServer`.
func TestHelperMCPStdioServer(t *testing.T) {
	if os.Getenv("HANDRAW_TEST_MCP_STDIO") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) != nil || req.ID == nil {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo":      map[string]any{"name": "mock-stdio", "title": "Mock Stdio MCP", "version": "0.1.0"},
				"capabilities":    map[string]any{"tools": map[string]any{}},
			}
		case "tools/list":
			result = map[string]any{
				"tools": []map[string]any{
					{"name": "echo_msg", "description": "Echo back input text"},
				},
			}
		case "tools/call":
			args, _ := req.Params["arguments"].(map[string]any)
			msg, _ := args["msg"].(string)
			result = map[string]any{
				"content": []map[string]any{{"type": "text", "text": "ECHO:" + msg}},
			}
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		fmt.Println(string(b))
	}
	os.Exit(0)
}

func TestProbeAndCallStdio(t *testing.T) {
	InvalidateCache("")
	cfg := ServerConfig{
		ID:        "mock-stdio",
		Transport: "stdio",
		Command:   os.Args[0],
		Args:      []string{"-test.run=TestHelperMCPStdioServer"},
		Env:       map[string]string{"HANDRAW_TEST_MCP_STDIO": "1"},
		Enabled:   true,
	}
	pr := Probe(context.Background(), cfg)
	if !pr.OK || pr.ServerName != "mock-stdio" || len(pr.Tools) != 1 || pr.Tools[0].Name != "echo_msg" {
		t.Fatalf("unexpected stdio ProbeResult: %+v", pr)
	}
	cr, err := CallTool(context.Background(), cfg, "echo_msg", map[string]any{"msg": "hello-mcp"})
	if err != nil || cr.IsError || cr.Text != "ECHO:hello-mcp" {
		t.Fatalf("unexpected stdio CallTool: res=%+v err=%v", cr, err)
	}
}

func TestProbeAndCallHTTP(t *testing.T) {
	InvalidateCache("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Mcp-Session-Id", "sess-123")
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2024-11-05",
				"serverInfo":      map[string]any{"name": "mock-http", "version": "2.0.0"},
			}
		case "tools/list":
			result = map[string]any{
				"tools": []map[string]any{{"name": "ping", "description": "Ping HTTP MCP"}},
			}
		case "tools/call":
			result = map[string]any{
				"content": []map[string]any{{"type": "text", "text": "PONG_OK"}},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer srv.Close()

	cfg := ServerConfig{
		ID:        "mock-http",
		Transport: "http",
		URL:       srv.URL,
		Enabled:   true,
	}
	pr := Probe(context.Background(), cfg)
	if !pr.OK || pr.ServerVersion != "2.0.0" || len(pr.Tools) != 1 || pr.Tools[0].Name != "ping" {
		t.Fatalf("unexpected http ProbeResult: %+v", pr)
	}
	cr, err := CallTool(context.Background(), cfg, "ping", nil)
	if err != nil || cr.IsError || cr.Text != "PONG_OK" {
		t.Fatalf("unexpected http CallTool: res=%+v err=%v", cr, err)
	}
}

func TestLiveHandrawMarkMCPProbe(t *testing.T) {
	bin := strings.TrimSpace(os.Getenv("HANDRAW_LIVE_MCP_BIN"))
	if bin == "" {
		t.Skip("set HANDRAW_LIVE_MCP_BIN to run live stdio MCP probe")
	}
	InvalidateCache("")
	pr := Probe(context.Background(), ServerConfig{
		ID:        "handraw-mark",
		Transport: "stdio",
		Command:   bin,
		Args:      []string{"mcp"},
		Enabled:   true,
	})
	if !pr.OK || len(pr.Tools) == 0 {
		t.Fatalf("live probe failed: %+v", pr)
	}
	t.Logf("live probe ok: %s %s (%d tools, %dms)", pr.ServerName, pr.ServerVersion, len(pr.Tools), pr.ElapsedMs)
}
