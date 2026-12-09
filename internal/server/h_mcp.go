package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/mcpclient"
	"github.com/yang0/handraw-client/internal/settings"
)

type mcpServerView struct {
	mcpclient.ServerConfig
	Probed        bool             `json:"probed"`
	OK            bool             `json:"ok,omitempty"`
	ServerName    string           `json:"serverName,omitempty"`
	ServerVersion string           `json:"serverVersion,omitempty"`
	ToolCount     int              `json:"toolCount"`
	Tools         []mcpclient.Tool `json:"tools,omitempty"`
	LastError     string           `json:"lastError,omitempty"`
}

func normalizeMCPConfig(in mcpclient.ServerConfig) (mcpclient.ServerConfig, error) {
	in.ID = strings.TrimSpace(in.ID)
	if !mcpclient.ValidID(in.ID) {
		return in, bad("MCP 标识无效（仅允许字母、数字、点、横线或下划线，长度 1~64）")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = in.ID
	}
	in.Transport = mcpclient.NormalizeTransport(in)
	in.Command = strings.TrimSpace(in.Command)
	in.URL = strings.TrimSpace(in.URL)
	if in.Transport == "http" {
		if !strings.HasPrefix(in.URL, "http://") && !strings.HasPrefix(in.URL, "https://") {
			return in, bad("HTTP MCP 需要提供有效的 http:// 或 https:// 地址")
		}
		in.Command = ""
		in.Args = nil
		in.Env = nil
	} else {
		if in.Command == "" {
			return in, bad("stdio MCP 需要提供可执行命令（command）")
		}
		in.URL = ""
		in.Headers = nil
	}
	return in, nil
}

func buildMCPServerViews(list []mcpclient.ServerConfig) []mcpServerView {
	views := make([]mcpServerView, 0, len(list))
	for _, cfg := range list {
		v := mcpServerView{ServerConfig: cfg}
		if pr, ok := mcpclient.GetCachedProbe(cfg); ok {
			v.Probed = true
			v.OK = pr.OK
			v.ServerName = firstStr(pr.ServerTitle, pr.ServerName)
			v.ServerVersion = pr.ServerVersion
			v.ToolCount = len(pr.Tools)
			v.Tools = pr.Tools
			v.LastError = pr.Error
		}
		views = append(views, v)
	}
	return views
}

func (s *Server) mcpList(w http.ResponseWriter, r *http.Request) (any, error) {
	st := settings.Get()
	return map[string]any{
		"items": buildMCPServerViews(st.MCPServers),
	}, nil
}

func (s *Server) mcpUpsert(w http.ResponseWriter, r *http.Request) (any, error) {
	var body mcpclient.ServerConfig
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	norm, err := normalizeMCPConfig(body)
	if err != nil {
		return nil, err
	}
	updated, err := settings.Update(func(st *settings.Settings) error {
		for i := range st.MCPServers {
			if strings.EqualFold(st.MCPServers[i].ID, norm.ID) {
				st.MCPServers[i] = norm
				return nil
			}
		}
		st.MCPServers = append(st.MCPServers, norm)
		return nil
	})
	if err != nil {
		return nil, err
	}
	mcpclient.InvalidateCache(norm.ID)
	return map[string]any{
		"ok":    true,
		"item":  norm,
		"items": buildMCPServerViews(updated.MCPServers),
	}, nil
}

func (s *Server) mcpImport(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		RawJSON string `json:"rawJson"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(body.RawJSON)
	if raw == "" {
		return nil, bad("请粘贴标准 mcpServers JSON 配置")
	}
	var wrapper struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	entries := map[string]json.RawMessage{}
	if json.Unmarshal([]byte(raw), &wrapper) == nil && len(wrapper.MCPServers) > 0 {
		entries = wrapper.MCPServers
	} else if err := json.Unmarshal([]byte(raw), &entries); err != nil || len(entries) == 0 {
		return nil, bad("无法解析 JSON，请提供标准 {\"mcpServers\": {...}} 格式")
	}

	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var imported []mcpclient.ServerConfig
	for _, id := range keys {
		var spec struct {
			Name      string            `json:"name"`
			Transport string            `json:"transport"`
			Type      string            `json:"type"`
			Command   string            `json:"command"`
			Args      []string          `json:"args"`
			Env       map[string]string `json:"env"`
			URL       string            `json:"url"`
			Headers   map[string]string `json:"headers"`
			Disabled  bool              `json:"disabled"`
		}
		if err := json.Unmarshal(entries[id], &spec); err != nil {
			return nil, bad(fmt.Sprintf("解析 %q 失败：%v", id, err))
		}
		norm, err := normalizeMCPConfig(mcpclient.ServerConfig{
			ID:        id,
			Name:      firstStr(spec.Name, id),
			Transport: firstStr(spec.Transport, spec.Type),
			Command:   spec.Command,
			Args:      spec.Args,
			Env:       spec.Env,
			URL:       spec.URL,
			Headers:   spec.Headers,
			Enabled:   !spec.Disabled,
		})
		if err != nil {
			return nil, bad(fmt.Sprintf("条目 %q 无效：%v", id, err))
		}
		imported = append(imported, norm)
	}

	updated, err := settings.Update(func(st *settings.Settings) error {
		for _, norm := range imported {
			replaced := false
			for i := range st.MCPServers {
				if strings.EqualFold(st.MCPServers[i].ID, norm.ID) {
					st.MCPServers[i] = norm
					replaced = true
					break
				}
			}
			if !replaced {
				st.MCPServers = append(st.MCPServers, norm)
			}
			mcpclient.InvalidateCache(norm.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":            true,
		"importedCount": len(imported),
		"items":         buildMCPServerViews(updated.MCPServers),
	}, nil
}

func (s *Server) mcpDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少 MCP 标识")
	}
	updated, err := settings.Update(func(st *settings.Settings) error {
		next := make([]mcpclient.ServerConfig, 0, len(st.MCPServers))
		for _, item := range st.MCPServers {
			if !strings.EqualFold(item.ID, id) {
				next = append(next, item)
			}
		}
		st.MCPServers = next
		return nil
	})
	if err != nil {
		return nil, err
	}
	mcpclient.InvalidateCache(id)
	return map[string]any{
		"ok":    true,
		"items": buildMCPServerViews(updated.MCPServers),
	}, nil
}

func (s *Server) mcpProbe(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少 MCP 标识")
	}
	st := settings.Get()
	var target *mcpclient.ServerConfig
	for i := range st.MCPServers {
		if strings.EqualFold(st.MCPServers[i].ID, id) {
			cfg := st.MCPServers[i]
			target = &cfg
			break
		}
	}
	if target == nil {
		return nil, bad("未找到该 MCP 服务：" + id)
	}
	pr := mcpclient.Probe(r.Context(), *target)
	return map[string]any{
		"ok":     pr.OK,
		"id":     target.ID,
		"result": pr,
		"items":  buildMCPServerViews(st.MCPServers),
	}, nil
}

func (s *Server) findEnabledMCPServer(id string) (mcpclient.ServerConfig, bool) {
	target := strings.TrimSpace(id)
	if target == "" {
		return mcpclient.ServerConfig{}, false
	}
	for _, cfg := range settings.Get().MCPServers {
		if cfg.Enabled && strings.EqualFold(cfg.ID, target) {
			return cfg, true
		}
	}
	return mcpclient.ServerConfig{}, false
}

// buildEnabledMCPToolsPromptBlock returns a compact list of enabled MCP servers
// and their tools for the article AI harness prompt (#436).
func (s *Server) buildEnabledMCPToolsPromptBlock(ctx context.Context) string {
	var enabled []mcpclient.ServerConfig
	for _, cfg := range settings.Get().MCPServers {
		if cfg.Enabled {
			enabled = append(enabled, cfg)
		}
	}
	if len(enabled) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n\n【已启用的本机 MCP 服务与工具（可直接通过工具 JSON 调用）】\n")
	sb.WriteString("调用格式：{\"tool\": \"mcp:<serverId>/<toolName>\", \"arguments\": {...}}（或 {\"tool\": \"mcp_call\", \"server\": \"<serverId>\", \"name\": \"<toolName>\", \"arguments\": {...}}）\n")
	for _, cfg := range enabled {
		pCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		pr := mcpclient.CachedProbe(pCtx, cfg)
		cancel()
		if !pr.OK || len(pr.Tools) == 0 {
			sb.WriteString(fmt.Sprintf("- MCP `%s`（%s）：暂未获取到工具列表（%s）\n", cfg.ID, firstStr(cfg.Name, cfg.ID), firstStr(pr.Error, "0 tools")))
			continue
		}
		sb.WriteString(fmt.Sprintf("- MCP `%s`（%s，共 %d 个工具）：\n", cfg.ID, firstStr(pr.ServerTitle, cfg.Name, cfg.ID), len(pr.Tools)))
		for _, t := range pr.Tools {
			desc := strings.ReplaceAll(strings.TrimSpace(t.Description), "\n", " ")
			if len([]rune(desc)) > 90 {
				desc = string([]rune(desc)[:90]) + "…"
			}
			if desc != "" {
				sb.WriteString(fmt.Sprintf("  • mcp:%s/%s — %s\n", cfg.ID, t.Name, desc))
			} else {
				sb.WriteString(fmt.Sprintf("  • mcp:%s/%s\n", cfg.ID, t.Name))
			}
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

func (s *Server) callConfiguredMCPTool(ctx context.Context, serverID, toolName string, args map[string]any) (mcpclient.CallResult, error) {
	cfg, ok := s.findEnabledMCPServer(serverID)
	if !ok {
		return mcpclient.CallResult{}, bad(fmt.Sprintf("未找到已启用的 MCP 服务 %q（请先在「设置 → MCP 服务」中配置并启用）", serverID))
	}
	return mcpclient.CallTool(ctx, cfg, toolName, args)
}

func (s *Server) harnessConfigureMCP(ctx context.Context, tc harnessToolCall, toolMode string) (string, bool, error) {
	action := strings.ToLower(strings.TrimSpace(tc.Action))
	if action == "" {
		if tc.ID != "" && (tc.Command != "" || tc.URL != "") {
			action = "upsert"
		} else {
			action = "list"
		}
	}
	switch action {
	case "list":
		list := settings.Get().MCPServers
		if len(list) == 0 {
			return "当前手绘风客户端尚未配置任何 MCP 服务。", true, nil
		}
		var sb strings.Builder
		for _, item := range list {
			state := "已启用"
			if !item.Enabled {
				state = "已停用"
			}
			ep := item.URL
			if item.Transport != "http" {
				ep = strings.TrimSpace(item.Command + " " + strings.Join(item.Args, " "))
			}
			sb.WriteString(fmt.Sprintf("- %s (%s, %s, %s): %s\n", item.ID, item.Name, item.Transport, state, ep))
		}
		return strings.TrimRight(sb.String(), "\n"), true, nil

	case "remove", "delete":
		if toolMode != "workspace-write" && toolMode != "full-access" {
			return "", false, bad("当前为只读模式，请切换到「文章库可写」或「本地命令」后再修改 MCP 配置")
		}
		id := strings.TrimSpace(tc.ID)
		if id == "" {
			return "", false, bad("configure_mcp remove 需要提供 id")
		}
		if _, err := settings.Update(func(st *settings.Settings) error {
			next := make([]mcpclient.ServerConfig, 0, len(st.MCPServers))
			for _, it := range st.MCPServers {
				if !strings.EqualFold(it.ID, id) {
					next = append(next, it)
				}
			}
			st.MCPServers = next
			return nil
		}); err != nil {
			return "", false, err
		}
		mcpclient.InvalidateCache(id)
		return fmt.Sprintf("已从手绘风客户端移除 MCP 服务 `%s`（立即生效，无需重启）。", id), true, nil

	case "upsert", "add", "install", "save":
		if toolMode != "workspace-write" && toolMode != "full-access" {
			return "", false, bad("当前为只读模式，请切换到「文章库可写」或「本地命令」后再安装 MCP")
		}
		enabled := true
		if tc.Enabled != nil {
			enabled = *tc.Enabled
		}
		norm, err := normalizeMCPConfig(mcpclient.ServerConfig{
			ID:        tc.ID,
			Name:      tc.Name,
			Transport: tc.Transport,
			Command:   tc.Command,
			Args:      tc.Args,
			Env:       tc.Env,
			URL:       tc.URL,
			Headers:   tc.Headers,
			Enabled:   enabled,
		})
		if err != nil {
			return "", false, err
		}
		if _, err := settings.Update(func(st *settings.Settings) error {
			for i := range st.MCPServers {
				if strings.EqualFold(st.MCPServers[i].ID, norm.ID) {
					st.MCPServers[i] = norm
					return nil
				}
			}
			st.MCPServers = append(st.MCPServers, norm)
			return nil
		}); err != nil {
			return "", false, err
		}
		mcpclient.InvalidateCache(norm.ID)
		pr := mcpclient.Probe(ctx, norm)
		if !pr.OK {
			return fmt.Sprintf("已保存 MCP `%s` 到手绘风客户端（无需重启，可在「设置 → MCP 服务」查看），但即时连通测试失败：%s", norm.ID, pr.Error), false, nil
		}
		names := make([]string, 0, len(pr.Tools))
		for _, t := range pr.Tools {
			names = append(names, t.Name)
		}
		return fmt.Sprintf("已成功将 MCP `%s`（%s %s）安装并启用到手绘风客户端（立即生效、无需重启，在「设置 → MCP 服务」即可查看）！连通测试通过（%dms），共发现 %d 个工具：%s",
			norm.ID, firstStr(pr.ServerTitle, pr.ServerName, norm.Name), pr.ServerVersion, pr.ElapsedMs, len(names), strings.Join(names, "、")), true, nil

	default:
		return "", false, bad("不支持的 configure_mcp action：" + action)
	}
}
