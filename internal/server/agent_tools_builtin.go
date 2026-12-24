package server

import (
	"context"
	"fmt"
	"strings"
)

func mkAgentToolParams(props map[string]any, required ...string) map[string]any {
	params := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		params["required"] = required
	}
	return params
}

// buildBuiltinAgentTools returns reusable base tools filtered by a profile's allowlist (#849).
func (s *Server) buildBuiltinAgentTools(allowlist []string, toolMode string) []AgentToolSpec {
	allow := map[string]bool{}
	for _, name := range allowlist {
		allow[strings.TrimSpace(name)] = true
	}
	var out []AgentToolSpec

	if allow["web_search"] {
		out = append(out, AgentToolSpec{
			Name:        "web_search",
			Description: "搜索外部公开网页资料，返回标题、摘要与链接",
			Parameters: mkAgentToolParams(map[string]any{
				"query": map[string]any{"type": "string", "description": "搜索关键词"},
			}, "query"),
			Permission: "read",
			Handler: func(ctx context.Context, args map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
				q := strings.TrimSpace(asString(args["query"]))
				res, cnt, err := s.searchExternalWeb(ctx, q)
				if err != nil {
					return AgentToolResult{Target: q, OK: false, Note: err.Error(), Output: fmt.Sprintf("web_search(%q) 失败：%s", q, err.Error())}
				}
				return AgentToolResult{
					Target:  q,
					OK:      true,
					Note:    fmt.Sprintf("%d 条结果", cnt),
					Preview: trimStepPreview(res),
					Output:  fmt.Sprintf("web_search(%q) 结果：\n%s", q, res),
				}
			},
		})
	}

	if allow["fetch_url"] {
		out = append(out, AgentToolSpec{
			Name:        "fetch_url",
			Description: "抓取指定网页、文档或文章的正文摘要",
			Parameters: mkAgentToolParams(map[string]any{
				"url": map[string]any{"type": "string", "description": "目标 http/https 链接"},
			}, "url"),
			Permission: "read",
			Handler: func(ctx context.Context, args map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
				u := strings.TrimSpace(asString(args["url"]))
				res, _, err := s.fetchExternalURLContext(ctx, u)
				if err != nil {
					return AgentToolResult{Target: u, OK: false, Note: err.Error(), Output: fmt.Sprintf("fetch_url(%q) 失败：%s", u, err.Error())}
				}
				return AgentToolResult{
					Target:  u,
					OK:      true,
					Preview: trimStepPreview(res),
					Output:  fmt.Sprintf("fetch_url(%q) 成功：\n%s", u, res),
				}
			},
		})
	}

	if allow["list_files"] {
		out = append(out, AgentToolSpec{
			Name:        "list_files",
			Description: "列出当前工作目录内的文件和子目录",
			Parameters: mkAgentToolParams(map[string]any{
				"path":     map[string]any{"type": "string", "description": "相对目录路径，默认 ."},
				"maxDepth": map[string]any{"type": "integer", "description": "遍历深度 1~5，默认 2"},
			}),
			Permission: "read",
			Handler: func(_ context.Context, args map[string]any, req *AgentRunRequest, tracker *AgentTracker) AgentToolResult {
				workDir := firstStr(tracker.WorkDir, req.WorkDir)
				p := firstStr(strings.TrimSpace(asString(args["path"])), ".")
				depth := 2
				if v, ok := args["maxDepth"].(float64); ok && v > 0 {
					depth = int(v)
				}
				res, cnt, err := s.localToolListFiles(workDir, p, depth)
				if err != nil {
					return AgentToolResult{Target: p, OK: false, Note: err.Error(), Output: fmt.Sprintf("list_files(%q) 失败：%s", p, err.Error())}
				}
				return AgentToolResult{Target: p, OK: true, Note: fmt.Sprintf("%d 项", cnt), Preview: trimStepPreview(res), Output: res}
			},
		})
	}

	if allow["read_file"] {
		out = append(out, AgentToolSpec{
			Name:        "read_file",
			Description: "读取当前工作目录内指定文本文件的内容",
			Parameters: mkAgentToolParams(map[string]any{
				"path":      map[string]any{"type": "string", "description": "相对文件路径"},
				"startLine": map[string]any{"type": "integer", "description": "起始行号（从 1 开始）"},
				"endLine":   map[string]any{"type": "integer", "description": "结束行号"},
			}, "path"),
			Permission: "read",
			Handler: func(_ context.Context, args map[string]any, req *AgentRunRequest, tracker *AgentTracker) AgentToolResult {
				workDir := firstStr(tracker.WorkDir, req.WorkDir)
				p := strings.TrimSpace(asString(args["path"]))
				sl, el := 0, 0
				if v, ok := args["startLine"].(float64); ok {
					sl = int(v)
				}
				if v, ok := args["endLine"].(float64); ok {
					el = int(v)
				}
				res, lines, err := s.localToolReadFile(workDir, p, sl, el)
				if err != nil {
					return AgentToolResult{Target: p, OK: false, Note: err.Error(), Output: fmt.Sprintf("read_file(%q) 失败：%s", p, err.Error())}
				}
				return AgentToolResult{Target: p, OK: true, Note: fmt.Sprintf("%d 行", lines), Preview: trimStepPreview(res), Output: res}
			},
		})
	}

	if allow["search_files"] {
		out = append(out, AgentToolSpec{
			Name:        "search_files",
			Description: "在当前工作目录内按关键词搜索文本内容",
			Parameters: mkAgentToolParams(map[string]any{
				"query": map[string]any{"type": "string", "description": "搜索关键词"},
				"path":  map[string]any{"type": "string", "description": "限定子目录，默认 ."},
			}, "query"),
			Permission: "read",
			Handler: func(_ context.Context, args map[string]any, req *AgentRunRequest, tracker *AgentTracker) AgentToolResult {
				workDir := firstStr(tracker.WorkDir, req.WorkDir)
				q := strings.TrimSpace(asString(args["query"]))
				p := strings.TrimSpace(asString(args["path"]))
				res, cnt, err := s.localToolSearchFiles(workDir, q, p)
				if err != nil {
					return AgentToolResult{Target: q, OK: false, Note: err.Error(), Output: fmt.Sprintf("search_files(%q) 失败：%s", q, err.Error())}
				}
				return AgentToolResult{Target: q, OK: true, Note: fmt.Sprintf("%d 处命中", cnt), Preview: trimStepPreview(res), Output: res}
			},
		})
	}

	if allow["write_file"] {
		out = append(out, AgentToolSpec{
			Name:             "write_file",
			Description:      "在当前工作目录内创建、覆写或追加文本文件",
			Permission:       "write",
			ApprovalCategory: "file_write",
			Parameters: mkAgentToolParams(map[string]any{
				"path":    map[string]any{"type": "string", "description": "相对路径"},
				"content": map[string]any{"type": "string", "description": "写入内容"},
				"append":  map[string]any{"type": "boolean", "description": "是否追加，默认 false"},
			}, "path", "content"),
			Handler: func(_ context.Context, args map[string]any, req *AgentRunRequest, tracker *AgentTracker) AgentToolResult {
				workDir := firstStr(tracker.WorkDir, req.WorkDir)
				p := strings.TrimSpace(asString(args["path"]))
				content := asString(args["content"])
				appendMode, _ := args["append"].(bool)
				rel, nBytes, err := s.localToolWriteFile(workDir, p, content, appendMode)
				if err != nil {
					return AgentToolResult{Target: p, OK: false, Note: err.Error(), Output: fmt.Sprintf("write_file(%q) 失败：%s", p, err.Error())}
				}
				return AgentToolResult{Target: rel, OK: true, Note: fmt.Sprintf("%d 字节", nBytes), Output: fmt.Sprintf("已写入 %s（%d 字节）", rel, nBytes)}
			},
		})
	}

	if allow["edit_file"] {
		out = append(out, AgentToolSpec{
			Name:             "edit_file",
			Description:      "对当前工作目录内文本文件做精确局部替换",
			Permission:       "write",
			ApprovalCategory: "file_write",
			Parameters: mkAgentToolParams(map[string]any{
				"path":       map[string]any{"type": "string", "description": "相对路径"},
				"oldText":    map[string]any{"type": "string", "description": "精确原始片段"},
				"newText":    map[string]any{"type": "string", "description": "替换后片段"},
				"replaceAll": map[string]any{"type": "boolean", "description": "是否替换全部匹配"},
			}, "path", "oldText", "newText"),
			Handler: func(_ context.Context, args map[string]any, req *AgentRunRequest, tracker *AgentTracker) AgentToolResult {
				workDir := firstStr(tracker.WorkDir, req.WorkDir)
				p := strings.TrimSpace(asString(args["path"]))
				oldText := asString(args["oldText"])
				newText := asString(args["newText"])
				replaceAll, _ := args["replaceAll"].(bool)
				rel, cnt, err := s.localToolEditFile(workDir, p, oldText, newText, replaceAll)
				if err != nil {
					return AgentToolResult{Target: p, OK: false, Note: err.Error(), Output: fmt.Sprintf("edit_file(%q) 失败：%s", p, err.Error())}
				}
				return AgentToolResult{Target: rel, OK: true, Note: fmt.Sprintf("替换 %d 处", cnt), Output: fmt.Sprintf("已局部修改 %s（替换 %d 处）", rel, cnt)}
			},
		})
	}

	if allow["run_command"] {
		out = append(out, AgentToolSpec{
			Name:             "run_command",
			Description:      "在工作目录下执行本机 Shell 命令或 CLI",
			Permission:       "exec",
			ApprovalCategory: "command",
			Parameters: mkAgentToolParams(map[string]any{
				"command":    map[string]any{"type": "string", "description": "要执行的命令行"},
				"timeoutSec": map[string]any{"type": "integer", "description": "超时秒数（5~90，默认 30）"},
			}, "command"),
			Handler: func(ctx context.Context, args map[string]any, req *AgentRunRequest, tracker *AgentTracker) AgentToolResult {
				workDir := firstStr(tracker.WorkDir, req.WorkDir)
				cmdStr := strings.TrimSpace(asString(args["command"]))
				timeoutSec := 30
				if v, ok := args["timeoutSec"].(float64); ok && v > 0 {
					timeoutSec = int(v)
				}
				res, exitCode, err := s.localToolRunCommand(ctx, workDir, cmdStr, timeoutSec)
				if err != nil {
					return AgentToolResult{Target: cmdStr, OK: false, Note: err.Error(), Output: fmt.Sprintf("run_command 失败：%s", err.Error())}
				}
				return AgentToolResult{
					Target:  cmdStr,
					OK:      exitCode == 0,
					Note:    fmt.Sprintf("exit %d", exitCode),
					Preview: trimStepPreview(res),
					Output:  fmt.Sprintf("命令退出码 %d，输出：\n%s", exitCode, res),
				}
			},
		})
	}

	if allow["configure_mcp"] {
		out = append(out, AgentToolSpec{
			Name:             "configure_mcp",
			Description:      "管理客户端 MCP 服务配置（立即生效并连通测试）",
			Permission:       "write",
			ApprovalCategory: "mcp_config",
			Parameters: mkAgentToolParams(map[string]any{
				"action":    map[string]any{"type": "string", "description": "操作：upsert | list | remove"},
				"id":        map[string]any{"type": "string", "description": "MCP 服务 ID"},
				"name":      map[string]any{"type": "string", "description": "显示名称"},
				"transport": map[string]any{"type": "string", "description": "stdio 或 http"},
				"command":   map[string]any{"type": "string", "description": "stdio 可执行文件"},
				"args":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"url":       map[string]any{"type": "string", "description": "http 服务地址"},
				"enabled":   map[string]any{"type": "boolean"},
			}, "action"),
			Handler: func(ctx context.Context, args map[string]any, _ *AgentRunRequest, tracker *AgentTracker) AgentToolResult {
				var tc harnessToolCall
				if raw, err := marshalJSON(args); err == nil {
					_ = unmarshalLooseJSON(raw, &tc)
				}
				tc.Tool = "configure_mcp"
				tm := ""
				if tracker != nil {
					tm = tracker.ToolMode
				}
				outText, ok, err := s.harnessConfigureMCP(ctx, tc, tm)
				if err != nil {
					return AgentToolResult{Target: tc.ID, OK: false, Note: err.Error(), Output: err.Error()}
				}
				return AgentToolResult{Target: firstStr(tc.ID, tc.Action), OK: ok, Note: tc.Action, Preview: trimStepPreview(outText), Output: outText, RefreshTools: true}
			},
		})
	}

	_ = toolMode
	return out
}

func marshalJSON(v any) (string, error) {
	b, err := jsonMarshalCompact(v)
	return string(b), err
}
