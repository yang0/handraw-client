package server

import (
	"context"
	"fmt"
	"strings"
)

func (s *Server) newArticleGeneralProfile() *AgentProfile {
	return &AgentProfile{
		ID:              "article",
		Name:            "文章写作与调研助手",
		Description:     "长文改稿、联网调研、文章库文件读写与排版助手",
		Scope:           "article",
		DefaultToolMode: "workspace-write",
		Scene:           "articleEdit",
		BaseTools:       []string{"web_search", "fetch_url", "list_files", "read_file", "search_files", "write_file", "edit_file", "run_command", "configure_mcp"},
		EnableMCP:       true,
		EnableSkills:    true,
		MaxHops:         20,
		BuildSystem: func(_ context.Context, req *AgentRunRequest) (string, error) {
			activeFile := strings.TrimSpace(asString(req.Context["activeFile"]))
			title := strings.TrimSpace(asString(req.Context["articleTitle"]))
			var ctxBuf strings.Builder
			if activeFile != "" {
				ctxBuf.WriteString(fmt.Sprintf("\n当前打开的文章文件：%s", activeFile))
			}
			if title != "" {
				ctxBuf.WriteString(fmt.Sprintf("\n当前文章标题：%s", title))
			}
			return `你是「手绘风（Handraw）」文章工作台的 AI 写作与调研助手。你可以调用联网搜索、网页抓取、本地文章库文件读写与 MCP 工具，帮用户完成资料核实、大纲策划、正文润色、结构重构与配图建议。回复保持清晰克制、结构化且可直接落地。` + ctxBuf.String(), nil
		},
	}
}

func (s *Server) newGeneralAssistantProfile() *AgentProfile {
	return &AgentProfile{
		ID:              "general",
		Name:            "通用 AI 助手",
		Description:     "跨栏目通用对话、联网查询与 MCP/Skill 协作助手",
		Scope:           "general",
		DefaultToolMode: "read-only",
		Scene:           "",
		BaseTools:       []string{"web_search", "fetch_url"},
		EnableMCP:       true,
		EnableSkills:    true,
		MaxHops:         12,
		BuildSystem: func(_ context.Context, _ *AgentRunRequest) (string, error) {
			return "你是「手绘风（Handraw）」客户端的通用 AI 助手。你可以按需使用联网搜索、网页抓取、已挂载的 Agent Skills 与 MCP 工具回答用户问题。回答清晰简洁、注重实用性。", nil
		},
	}
}
