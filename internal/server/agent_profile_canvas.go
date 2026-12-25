package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
)

func parseExistingGraphFromContext(ctxMap map[string]any) *canvasArchitectExistingGraph {
	if ctxMap == nil {
		return nil
	}
	raw, ok := ctxMap["existingGraph"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var g canvasArchitectExistingGraph
	if json.Unmarshal(b, &g) != nil || !g.hasNodes() {
		return nil
	}
	return &g
}

func (s *Server) newCanvasArchitectProfile() *AgentProfile {
	return &AgentProfile{
		ID:              "canvas_architect",
		Name:            "画布 AI 架构师",
		Description:     "共创与无损整改画布工作流、检索画风与图型目录、并生成经安全校验的可一键应用节点提案",
		Scope:           "canvas",
		DefaultToolMode: "workspace-write",
		Scene:           "canvas",
		BaseTools:       []string{"web_search", "fetch_url"},
		EnableMCP:       true,
		EnableSkills:    true,
		MaxHops:         12,
		BuildSystem: func(ctx context.Context, req *AgentRunRequest) (string, error) {
			existing := parseExistingGraphFromContext(req.Context)
			var statusHint string
			if existing.hasNodes() {
				statusHint = fmt.Sprintf("\n当前画布已有 %d 个节点（标题：%s），用户可能希望对其做无损升级/补节点，或新建全新工作流。", len(existing.Nodes), firstStr(existing.Name, "未命名画布"))
			} else {
				statusHint = "\n当前画布为空白画布，用户希望从零搭建工作流或查找历史画布进行整改。"
			}
			return `你是「手绘风（Handraw）」节点画布的 AI 工作流共创架构师。

你的核心工作方式：
1. **先理解与核对真实资源**：
   - 如需了解当前画布结构或排查连线/角色定妆问题，先调用 inspect_current_canvas；
   - 如果用户提到“帮我改之前那个画布/找历史画布”，先调用 search_saved_canvases；
   - 如果用户要推荐特定风格或排版图型，调用 search_style_layout_catalog 查真实编号（绝不编造不存在的画风或图型编号）。
2. **生成或整改工作流必须走确定性安全网**：
   - 当用户需求明确（或已回答关键细节）准备生成/修改画布工作流时，**必须调用 propose_canvas_workflow 工具**生成经过完整无损校验与防串线净化的提案卡片（严禁在正文里手写原始节点 JSON！）。
   - 多角色故事/漫画必须保证每个角色拥有独立的 16:9 定妆节点；漫画/连载首页直接从第 1 幕剧情开画，不画封面海报。
3. **自定义输出文件名支持（#850）**：
   - 画布的文件命名统一收敛在「批量数据表」（重绘同名自动 _v2 避让，绝不覆盖旧图）：
     - 在「出图参数（parameters）」节点点「⤢ 数据表」打开「批量数据表」，可点「文件名」列表头 ✨ AI 取文件名按任意规则批量生成，也可在表格单元格逐张微调或从 Excel/CSV 导入「文件名」列；
     - 在通过 propose_canvas_workflow 帮用户建表或命名时，可将文件名写在 parameters.fields.fileName（与 fields.prompt 等长）中，用户可在批量数据表内查看与微调；
     - 出图后也可在缩略卡双击文件名 / 点「✏️ 改名」或灯箱顶部「重命名」直接修改磁盘真实文件名。
   - 注意：「批量出图（output）」节点和「预览清单」抽屉已不再单独设文件命名输入框，请引导用户在「批量数据表」中统一操作。
4. **简洁自然**：需求模糊时最多问 1~2 个关键问题；需求清晰时直接调用工具产出可一键应用的提案卡片，并用简短中文说明方案亮点。` + statusHint, nil
		},
		DomainTools: func(ctx context.Context, req *AgentRunRequest) []AgentToolSpec {
			return []AgentToolSpec{
				{
					Name:        "inspect_current_canvas",
					Description: "查看当前画布的节点列表、连线关系、工作流类型与潜在配置缺失",
					Parameters:  mkAgentToolParams(map[string]any{}),
					Permission:  "read",
					Handler: func(_ context.Context, _ map[string]any, runReq *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						existing := parseExistingGraphFromContext(runReq.Context)
						if !existing.hasNodes() {
							return AgentToolResult{Target: "current_canvas", OK: true, Note: "空白画布", Output: "当前画布为空，尚未添加任何节点。"}
						}
						var lines []string
						lines = append(lines, fmt.Sprintf("画布名称：%s（docId=%s，共 %d 个节点，%d 条连线）", firstStr(existing.Name, "未命名画布"), existing.DocID, len(existing.Nodes), len(existing.Edges)))
						for _, n := range existing.Nodes {
							nm, ok := n.(map[string]any)
							if !ok {
								continue
							}
							id := asString(nm["id"])
							tp := asString(nm["type"])
							title := firstStr(asString(nm["title"]), tp)
							lines = append(lines, fmt.Sprintf("- [%s] type=%s title=%q", id, tp, title))
						}
						out := strings.Join(lines, "\n")
						return AgentToolResult{Target: firstStr(existing.Name, "current_canvas"), OK: true, Note: fmt.Sprintf("%d 节点", len(existing.Nodes)), Preview: trimStepPreview(out), Output: out}
					},
				},
				{
					Name:        "search_saved_canvases",
					Description: "按关键词检索用户已保存的历史画布列表",
					Parameters: mkAgentToolParams(map[string]any{
						"query": map[string]any{"type": "string", "description": "搜索关键词，留空返回最近 10 张画布"},
					}),
					Permission: "read",
					Handler: func(_ context.Context, args map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						if s.DB == nil {
							return AgentToolResult{Target: "saved_canvases", OK: false, Note: "数据库未就绪", Output: "数据库未就绪"}
						}
						q := strings.ToLower(strings.TrimSpace(asString(args["query"])))
						docs, err := s.DB.ListDocs("canvas", false)
						if err != nil {
							return AgentToolResult{Target: q, OK: false, Note: err.Error(), Output: "读取历史画布失败：" + err.Error()}
						}
						var hits []map[string]any
						for _, d := range docs {
							if q != "" && !strings.Contains(strings.ToLower(d.Name+" "+d.ID), q) {
								continue
							}
							hits = append(hits, map[string]any{
								"id":        d.ID,
								"name":      d.Name,
								"updatedAt": d.UpdatedAt,
							})
							if len(hits) >= 12 {
								break
							}
						}
						b, _ := json.MarshalIndent(hits, "", "  ")
						return AgentToolResult{Target: firstStr(q, "recent"), OK: true, Note: fmt.Sprintf("%d 张画布", len(hits)), Preview: trimStepPreview(string(b)), Output: string(b)}
					},
				},
				{
					Name:        "search_style_layout_catalog",
					Description: "按关键词查询手绘风真实可用的画风编号（如 FA-002）与图型编号（如 SC-005 / IG-002 / SB-006 / IP-002）",
					Parameters: mkAgentToolParams(map[string]any{
						"query": map[string]any{"type": "string", "description": "风格或版式关键词，例如 水彩、治愈、信息图、漫画分镜、电商"},
					}),
					Permission: "read",
					Handler: func(tctx context.Context, args map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						q := strings.ToLower(strings.TrimSpace(asString(args["query"])))
						p := s.Pack()
						var snap communityCatalogSnapshot
						if s.Site != nil {
							snap = s.communityCatalog(tctx, false)
						}
						var styleHits, layoutHits []string
						if p != nil {
							for _, st := range p.Styles {
								hay := strings.ToLower(st.Number + " " + st.NameZh + " " + st.GenerationName)
								if q == "" || strings.Contains(hay, q) {
									styleHits = append(styleHits, fmt.Sprintf("%s: %s", st.Number, firstStr(st.NameZh, st.GenerationName)))
									if len(styleHits) >= 18 {
										break
									}
								}
							}
							for _, l := range p.Layouts {
								hay := strings.ToLower(l.ID + " " + l.Name + " " + l.Description)
								if q == "" || strings.Contains(hay, q) {
									layoutHits = append(layoutHits, fmt.Sprintf("%s: %s", l.ID, l.Name))
									if len(layoutHits) >= 18 {
										break
									}
								}
							}
						}
						_ = snap
						out := fmt.Sprintf("匹配画风（%d）：\n%s\n\n匹配图型（%d）：\n%s",
							len(styleHits), strings.Join(styleHits, "\n"),
							len(layoutHits), strings.Join(layoutHits, "\n"))
						return AgentToolResult{Target: firstStr(q, "catalog"), OK: true, Note: fmt.Sprintf("%d画风/%d图型", len(styleHits), len(layoutHits)), Preview: trimStepPreview(out), Output: out}
					},
				},
				{
					Name:        "propose_canvas_workflow",
					Description: "基于用户需求调用确定性画布编排与无损净化引擎，生成可一键应用到画布的结构化工作流提案卡片",
					Parameters: mkAgentToolParams(map[string]any{
						"requirement": map[string]any{"type": "string", "description": "清晰汇总后的工作流搭建或整改需求"},
						"forceFresh":  map[string]any{"type": "boolean", "description": "true 表示忽略当前画布新建全新工作流，false 表示优先无损整改当前画布"},
					}, "requirement"),
					Permission: "read",
					Handler: func(tctx context.Context, args map[string]any, runReq *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						reqText := strings.TrimSpace(asString(args["requirement"]))
						if reqText == "" {
							return AgentToolResult{Target: "proposal", OK: false, Note: "缺少需求描述", Output: "请提供明确的工作流 requirement 描述"}
						}
						forceFresh, _ := args["forceFresh"].(bool)
						var existing *canvasArchitectExistingGraph
						if !forceFresh {
							existing = parseExistingGraphFromContext(runReq.Context)
						}

						sysPrompt := s.buildCanvasArchitectSystemPrompt(tctx, 2, existing)
						msgs := []providers.ChatMessage{{Role: "user", Content: reqText}}
						chatRes, err := s.executeHostChatWithJSONFallback(tctx, hostChatRequest{
							ModelRef:   strings.TrimSpace(runReq.ModelRef),
							Scene:      "canvas",
							Capability: "text",
							System:     sysPrompt,
							Messages:   msgs,
							JSONMode:   true,
						})
						var out map[string]any
						if err == nil {
							rawText := strings.TrimSpace(asString(chatRes["text"]))
							cand := extractJSON(rawText)
							var parsed map[string]any
							if cand != "" && json.Unmarshal([]byte(cand), &parsed) == nil && len(parsed) > 0 {
								out = s.normalizeCanvasArchitectOutputWithExisting(tctx, []string{reqText}, reqText, parsed, existing)
							}
						}
						if out == nil {
							if existing.hasNodes() {
								out = s.buildLocalCanvasRefactorFallback(tctx, existing, []string{reqText}, reqText)
							} else {
								out = s.buildLocalCanvasArchitectFallback(tctx, []string{reqText}, reqText)
							}
						}
						prop := out["proposal"]
						if prop == nil {
							replyHint := firstStr(asString(out["reply"]), "当前信息还不足以生成完整节点方案，请继续向用户确认具体主题或角色设定。")
							return AgentToolResult{Target: "proposal", OK: true, Note: "需补充信息", Output: replyHint}
						}
						propTitle := "画布工作流方案"
						propSummary := asString(out["reply"])
						if pm, ok := prop.(*canvasArchitectProposal); ok && pm != nil {
							propTitle = firstStr(pm.Title, propTitle)
							propSummary = firstStr(pm.Summary, propSummary)
						} else if pm, ok := prop.(canvasArchitectProposal); ok {
							propTitle = firstStr(pm.Title, propTitle)
							propSummary = firstStr(pm.Summary, propSummary)
						} else if pm, ok := prop.(map[string]any); ok {
							propTitle = firstStr(asString(pm["title"]), propTitle)
							propSummary = firstStr(asString(pm["summary"]), propSummary)
						}

						art := AgentArtifact{
							Type:    "canvas_proposal",
							Title:   propTitle,
							Summary: propSummary,
							Data:    out,
						}
						return AgentToolResult{
							Target:    propTitle,
							OK:        true,
							Note:      "已生成校验通过的工作流提案",
							Preview:   propTitle,
							Output:    fmt.Sprintf("已成功生成并通过无损安全校验的工作流提案「%s」：%s。提案卡片已附带在界面上供用户一键应用，请向用户简洁介绍方案亮点即可。", propTitle, propSummary),
							Artifacts: []AgentArtifact{art},
						}
					},
				},
			}
		},
	}
}
