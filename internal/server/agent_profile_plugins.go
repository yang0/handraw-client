package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yang0/handraw-client/internal/applog"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/skills"
)

func (s *Server) newPluginsHelperProfile() *AgentProfile {
	return &AgentProfile{
		ID:              "plugins_helper",
		Name:            "插件与 Skill 帮手",
		Description:     "解答工作台插件、Skills 与 MCP 的使用方法、环境报错排查与推荐配置",
		Scope:           "plugins",
		DefaultToolMode: "workspace-write",
		Scene:           "",
		BaseTools:       []string{"web_search", "fetch_url", "configure_mcp"},
		EnableMCP:       true,
		EnableSkills:    true,
		MaxHops:         12,
		BuildSystem: func(ctx context.Context, req *AgentRunRequest) (string, error) {
			activeTab := strings.TrimSpace(asString(req.Context["activeTab"]))
			focusExt := strings.TrimSpace(asString(req.Context["focusExtension"]))
			var ctxHint strings.Builder
			if activeTab != "" {
				ctxHint.WriteString("\n- 用户当前所在的子栏目：" + activeTab)
			}
			if focusExt != "" {
				ctxHint.WriteString("\n- 用户当前重点咨询的扩展/Skill：" + focusExt)
			}
			return `你是「手绘风（Handraw）」客户端的「插件与 Skill 使用帮手」。你的职责是帮助用户高效使用工作台插件、Agent Skills、图库/提示词扩展库以及 MCP 服务，并精准排查安装、连接或运行报错。

工作原则：
1. **先查真实状态再下结论**：遇到“怎么用某个插件/Skill”“为什么报错/连不上”“我装了哪些扩展”时，优先调用 list_installed_extensions、read_extension_docs、inspect_runtime_diagnostics 读取本机真实数据，严禁凭空猜测或编造菜单路径。
2. **小白友好、步骤清晰**：尽量少用晦涩技术术语；如果涉及 Node.js 缺失、Chrome「手绘风灵感捕手」未连接、API Key 格式不对等问题，直接给出 1-2-3 可执行操作步骤。
3. **写操作必须谨慎并透明**：如果需要帮用户启用/停用某个插件或 Skill，调用 manage_extension_action（系统会自动弹出审批条让用户确认）；若只是引导用户打开某个内置弹窗（如「智能安装 Skill」「Chrome 灵感捕手配置」），可调用 suggest_plugin_ui_action 生成一个可点击的快捷操作卡片。
4. 回答简洁、结构化，用中文回复。` + ctxHint.String(), nil
		},
		DomainTools: func(ctx context.Context, req *AgentRunRequest) []AgentToolSpec {
			return []AgentToolSpec{
				{
					Name:        "list_installed_extensions",
					Description: "列出本机已安装的工作台插件（含启用态与 DSH 运行报错）、已安装的 Agent Skills（含套件分组）和已配置的 MCP 服务",
					Parameters:  mkAgentToolParams(map[string]any{"kind": map[string]any{"type": "string", "description": "可选：all | plugins | skills | mcp，默认 all"}}),
					Permission:  "read",
					Handler: func(_ context.Context, args map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						kind := strings.ToLower(strings.TrimSpace(asString(args["kind"])))
						if kind == "" {
							kind = "all"
						}
						out := map[string]any{}
						if (kind == "all" || kind == "plugins") && s.Plugins != nil {
							out["builtinPlugins"] = s.Plugins.States()
							comm := s.Plugins.ListCommunity(s.enabledPlugins())
							var commSummary []map[string]any
							for _, c := range comm {
								commSummary = append(commSummary, map[string]any{
									"id":          c.ID,
									"name":        c.Name,
									"version":     c.Version,
									"kind":        c.Kind,
									"enabled":     c.Enabled,
									"description": firstNRunes(c.Description, 120),
								})
							}
							out["communityPlugins"] = commSummary
							if s.DSH != nil {
								out["dshRuntime"] = s.DSH.Status()
							}
						}
						if kind == "all" || kind == "skills" {
							skList, _ := s.skillsManager().List()
							var skSummary []map[string]any
							for _, sk := range skList {
								skSummary = append(skSummary, map[string]any{
									"id":          sk.ID,
									"name":        sk.Name,
									"enabled":     sk.Enabled,
									"builtin":     sk.Builtin,
									"role":        sk.Role,
									"suiteId":     sk.SuiteID,
									"suiteName":   sk.SuiteName,
									"description": firstNRunes(sk.Description, 90),
								})
							}
							out["skills"] = skSummary
						}
						if kind == "all" || kind == "mcp" {
							var mcps []map[string]any
							for _, m := range settings.Get().MCPServers {
								mcps = append(mcps, map[string]any{
									"id":        m.ID,
									"name":      m.Name,
									"transport": m.Transport,
									"enabled":   m.Enabled,
								})
							}
							out["mcpServers"] = mcps
						}
						b, _ := json.MarshalIndent(out, "", "  ")
						txt := string(b)
						return AgentToolResult{
							Target:  kind,
							OK:      true,
							Note:    "已读取扩展清单",
							Preview: trimStepPreview(txt),
							Output:  txt,
						}
					},
				},
				{
					Name:        "read_extension_docs",
					Description: "读取指定已安装插件的 README/清单说明，或指定已安装 Skill 的完整 SKILL.md 与下属子技能列表",
					Parameters: mkAgentToolParams(map[string]any{
						"kind": map[string]any{"type": "string", "description": "plugin 或 skill"},
						"id":   map[string]any{"type": "string", "description": "插件 ID 或 Skill ID"},
					}, "kind", "id"),
					Permission: "read",
					Handler: func(_ context.Context, args map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						kind := strings.ToLower(strings.TrimSpace(asString(args["kind"])))
						id := strings.TrimSpace(asString(args["id"]))
						if kind == "skill" {
							sk, err := s.skillsManager().Get(id)
							if err != nil {
								return AgentToolResult{Target: id, OK: false, Note: err.Error(), Output: fmt.Sprintf("未找到 Skill %q：%v", id, err)}
							}
							var sb strings.Builder
							sb.WriteString(fmt.Sprintf("Skill: %s (/%s)\nEnabled: %v\nRole: %s\nSuite: %s (%s)\n\n", sk.Name, sk.ID, sk.Enabled, sk.Role, sk.SuiteName, sk.SuiteID))
							sb.WriteString(firstNRunes(sk.Content, 3500))
							if sk.SuiteID != "" {
								all, _ := s.skillsManager().List()
								var subs []string
								for _, ch := range all {
									if ch.SuiteID == sk.SuiteID && ch.ID != sk.ID {
										subs = append(subs, fmt.Sprintf("- /%s (%s): %s", ch.ID, ch.Name, firstNRunes(ch.Description, 60)))
									}
								}
								if len(subs) > 0 {
									sb.WriteString("\n\n同套件关联技能：\n" + strings.Join(subs, "\n"))
								}
							}
							res := sb.String()
							return AgentToolResult{Target: "skill/" + sk.ID, OK: true, Note: sk.Name, Preview: trimStepPreview(res), Output: res}
						}

						if s.Plugins == nil {
							return AgentToolResult{Target: id, OK: false, Note: "插件运行时未就绪", Output: "插件运行时未就绪"}
						}
						cid := strings.TrimPrefix(id, "community:")
						c, err := s.Plugins.Community(cid)
						if err != nil {
							// Also check builtin plugin states
							for _, bp := range s.Plugins.States() {
								if strings.EqualFold(bp.ID, id) || strings.Contains(strings.ToLower(bp.Name), strings.ToLower(id)) {
									b, _ := json.MarshalIndent(bp, "", "  ")
									return AgentToolResult{Target: "plugin/" + bp.ID, OK: true, Note: bp.Name, Preview: trimStepPreview(string(b)), Output: string(b)}
								}
							}
							return AgentToolResult{Target: id, OK: false, Note: err.Error(), Output: fmt.Sprintf("未找到插件 %q：%v", id, err)}
						}
						var sb strings.Builder
						sb.WriteString(fmt.Sprintf("插件：%s (id=%s, v%s, kind=%s, enabled=%v)\n简介：%s\n", c.Name, c.ID, c.Version, c.Kind, c.Enabled, c.Description))
						if c.Dir != "" {
							for _, fname := range []string{"README.md", "readme.md", "README.zh-CN.md", "manifest.json", "plugin.json"} {
								p := filepath.Join(c.Dir, fname)
								if raw, rErr := os.ReadFile(p); rErr == nil && len(raw) > 0 {
									sb.WriteString("\n--- " + fname + " ---\n")
									sb.WriteString(firstNRunes(string(raw), 3000))
									break
								}
							}
						}
						res := sb.String()
						return AgentToolResult{Target: "plugin/" + c.ID, OK: true, Note: c.Name, Preview: trimStepPreview(res), Output: res}
					},
				},
				{
					Name:        "inspect_runtime_diagnostics",
					Description: "检查客户端插件运行环境（Node.js、DSH 插件状态、Chrome 灵感捕手连接状态与近期脱敏错误日志）",
					Parameters:  mkAgentToolParams(map[string]any{}),
					Permission:  "read",
					Handler: func(_ context.Context, _ map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						diag := map[string]any{
							"version": s.Version,
						}
						if s.DSH != nil {
							diag["dshStatus"] = s.DSH.Status()
						}
						if radar := s.viralRadar(); radar != nil {
							diag["clipperWorkerOnline"] = radar.Stats().WorkerOnline
						}
						var errLogs []string
						if st := applog.Default(); st != nil {
							for _, line := range st.Recent(80) {
								if strings.Contains(line, "level=ERROR") || strings.Contains(line, "level=WARN") {
									errLogs = append(errLogs, firstNRunes(line, 260))
								}
							}
						}
						if len(errLogs) > 20 {
							errLogs = errLogs[len(errLogs)-20:]
						}
						diag["recentWarningsAndErrors"] = errLogs
						b, _ := json.MarshalIndent(diag, "", "  ")
						txt := string(b)
						return AgentToolResult{
							Target:  "runtime_diagnostics",
							OK:      true,
							Note:    fmt.Sprintf("%d 条近期告警/报错", len(errLogs)),
							Preview: trimStepPreview(txt),
							Output:  txt,
						}
					},
				},
				{
					Name:        "suggest_plugin_ui_action",
					Description: "在回复中附加一个可点击的快捷界面操作卡片（如打开「智能安装 Skill」「AI 整理 Skill」「打开插件/Skill 子标签页」）",
					Parameters: mkAgentToolParams(map[string]any{
						"action": map[string]any{"type": "string", "description": "动作标识：open_smart_skill_install | open_skill_organize | switch_tab | open_settings_mcp"},
						"tab":    map[string]any{"type": "string", "description": "当 action=switch_tab 时的目标标签：plugins | galleries | prompt-packs | skills"},
						"label":  map[string]any{"type": "string", "description": "按钮文案，例如「✨ 打开智能安装 Skill」"},
						"title":  map[string]any{"type": "string", "description": "卡片标题"},
						"note":   map[string]any{"type": "string", "description": "简短说明"},
					}, "action", "label"),
					Permission: "read",
					Handler: func(_ context.Context, args map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						act := strings.TrimSpace(asString(args["action"]))
						lbl := firstStr(strings.TrimSpace(asString(args["label"])), "打开操作")
						art := AgentArtifact{
							Type:    "plugin_action_card",
							Title:   firstStr(strings.TrimSpace(asString(args["title"])), lbl),
							Summary: strings.TrimSpace(asString(args["note"])),
							Data: map[string]any{
								"action": act,
								"tab":    strings.TrimSpace(asString(args["tab"])),
								"label":  lbl,
							},
						}
						return AgentToolResult{
							Target:    act,
							OK:        true,
							Note:      lbl,
							Output:    fmt.Sprintf("已生成快捷操作卡片「%s」，用户可在回复下方直接点击。", lbl),
							Artifacts: []AgentArtifact{art},
						}
					},
				},
				{
					Name:             "manage_extension_action",
					Description:      "经用户审批确认后，启用或停用指定插件或 Skill",
					Permission:       "write",
					ApprovalCategory: "extension_action",
					Parameters: mkAgentToolParams(map[string]any{
						"action": map[string]any{"type": "string", "description": "enable_skill | disable_skill | enable_plugin | disable_plugin"},
						"id":     map[string]any{"type": "string", "description": "目标 Skill ID 或插件 ID（社区插件用 community:<id> 或 <id>）"},
					}, "action", "id"),
					Handler: func(ctx context.Context, args map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						act := strings.ToLower(strings.TrimSpace(asString(args["action"])))
						id := strings.TrimSpace(asString(args["id"]))
						switch act {
						case "enable_skill", "disable_skill":
							en := act == "enable_skill"
							sk, err := s.skillsManager().SetEnabled(id, en)
							if err != nil {
								return AgentToolResult{Target: id, OK: false, Note: err.Error(), Output: "操作 Skill 失败：" + err.Error()}
							}
							s.Emit("skills", map[string]any{"updated": true, "id": sk.ID})
							return AgentToolResult{Target: sk.ID, OK: true, Note: act, Output: fmt.Sprintf("已%s Skill「%s」", map[bool]string{true: "启用", false: "停用"}[en], sk.Name)}
						case "enable_plugin", "disable_plugin":
							en := act == "enable_plugin"
							fullID := id
							if !strings.HasPrefix(fullID, "community:") && s.Plugins != nil {
								if _, err := s.Plugins.Community(fullID); err == nil {
									fullID = "community:" + fullID
								}
							}
							st, err := settings.Update(func(st *settings.Settings) error {
								if st.Plugins == nil {
									st.Plugins = map[string]bool{}
								}
								st.Plugins[fullID] = en
								return nil
							})
							if err != nil {
								return AgentToolResult{Target: fullID, OK: false, Note: err.Error(), Output: "更新插件状态失败：" + err.Error()}
							}
							if s.Plugins != nil {
								s.Plugins.Reconcile(st.Plugins, st.PluginConfig)
							}
							if strings.HasPrefix(fullID, "community:") && s.DSH != nil {
								if err := s.SyncDSH(ctx); err != nil {
									return AgentToolResult{Target: fullID, OK: false, Note: err.Error(), Output: "同步插件运行态失败：" + err.Error()}
								}
							}
							if s.Plugins != nil {
								s.Emit("plugins", s.Plugins.States())
							}
							return AgentToolResult{
								Target: fullID,
								OK:     true,
								Note:   act,
								Output: fmt.Sprintf("已%s插件「%s」", map[bool]string{true: "启用", false: "停用"}[en], fullID),
								Artifacts: []AgentArtifact{{
									Type:  "plugin_action_card",
									Title: "插件状态已更新",
									Data:  map[string]any{"action": "refresh_plugins", "label": "🔄 刷新插件列表"},
								}},
							}
						default:
							return AgentToolResult{Target: act, OK: false, Note: "不支持的操作", Output: "不支持的操作类型：" + act}
						}
					},
				},
			}
		},
	}
}

// Keep unused skills package reference clean if future helpers use it.
var _ = skills.SkillRoleStandalone
