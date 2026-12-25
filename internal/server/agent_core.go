package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/mcpclient"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
)

const (
	agentMaxToolsPerHop = 4
	agentDefaultMaxHops = 20
)

// AgentArtifact is a structured domain payload returned alongside an agent reply
// (e.g. canvas workflow proposal, plugin quick-action card, article diff card).
type AgentArtifact struct {
	Type    string `json:"type"`
	Title   string `json:"title,omitempty"`
	Summary string `json:"summary,omitempty"`
	Data    any    `json:"data,omitempty"`
}

// AgentToolResult is the structured return value of any built-in or domain tool.
type AgentToolResult struct {
	Output       string
	OK           bool
	Target       string
	Note         string
	Preview      string
	Diff         string
	Artifacts    []AgentArtifact
	RefreshTools bool
}

// AgentAttachment represents a user-attached image or text/code/log file
// submitted alongside a prompt to POST /api/agent/run (#851).
type AgentAttachment struct {
	Name     string `json:"name"`
	MimeType string `json:"mimeType,omitempty"`
	Kind     string `json:"kind,omitempty"`    // "image" | "text"
	DataURL  string `json:"dataUrl,omitempty"` // data:image/...;base64,...
	Text     string `json:"text,omitempty"`
	Size     int    `json:"size,omitempty"`
}

// AgentRunRequest is the unified input accepted by POST /api/agent/run.
type AgentRunRequest struct {
	Scope           string                  `json:"scope"`
	Profile         string                  `json:"profile"`
	TraceID         string                  `json:"traceId,omitempty"`
	SessionKey      string                  `json:"sessionKey,omitempty"`
	WorkDir         string                  `json:"workDir,omitempty"`
	ToolMode        string                  `json:"toolMode,omitempty"` // read-only | workspace-write | full-access
	RequireApproval *bool                   `json:"requireApproval,omitempty"`
	ModelRef        string                  `json:"modelRef,omitempty"`
	SkillIDs        []string                `json:"skillIds,omitempty"`
	Messages        []providers.ChatMessage `json:"messages"`
	Attachments     []AgentAttachment       `json:"attachments,omitempty"`
	Context         map[string]any          `json:"context,omitempty"`
}

// AgentTracker records live steps, artifacts, and token usage for one Agent run.
type AgentTracker struct {
	Scope           string
	ProfileID       string
	TraceID         string
	SessionKey      string
	WorkDir         string
	ToolMode        string
	RequireApproval bool
	Steps           []harnessResearchStep
	Artifacts       []AgentArtifact
	Usage           harnessTokenUsage
}

// AgentToolHandler executes one tool invocation inside the unified Agent loop.
type AgentToolHandler func(ctx context.Context, args map[string]any, req *AgentRunRequest, tracker *AgentTracker) AgentToolResult

// AgentToolSpec declares a built-in or domain tool with schema, permission level, and handler.
type AgentToolSpec struct {
	Name             string
	Description      string
	Parameters       map[string]any
	Permission       string // "read" | "write" | "exec"
	ApprovalCategory string // optional approval category; non-empty triggers human-in-the-loop gate when RequireApproval=true
	Handler          AgentToolHandler
}

// AgentProfile defines a modular, domain-specific assistant overlay on top of Agent Core.
type AgentProfile struct {
	ID              string
	Name            string
	Description     string
	Scope           string
	DefaultToolMode string // read-only | workspace-write | full-access
	Scene           string // AI scene key for default model routing (e.g. "articleEdit", "canvas", "")
	BaseTools       []string
	EnableMCP       bool
	EnableSkills    bool
	MaxHops         int
	BuildSystem     func(ctx context.Context, req *AgentRunRequest) (string, error)
	DomainTools     func(ctx context.Context, req *AgentRunRequest) []AgentToolSpec
}

// AgentProfileSummary is returned by GET /api/agent/profiles.
type AgentProfileSummary struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Scope           string   `json:"scope"`
	DefaultToolMode string   `json:"defaultToolMode"`
	BaseTools       []string `json:"baseTools,omitempty"`
	EnableMCP       bool     `json:"enableMcp"`
	EnableSkills    bool     `json:"enableSkills"`
}

func (s *Server) agentProfilesMap() map[string]*AgentProfile {
	profiles := []*AgentProfile{
		s.newPluginsHelperProfile(),
		s.newCanvasArchitectProfile(),
		s.newArticleGeneralProfile(),
		s.newGeneralAssistantProfile(),
		s.newAppHelpProfile(),
	}
	out := make(map[string]*AgentProfile, len(profiles))
	for _, p := range profiles {
		if p != nil && p.ID != "" {
			out[p.ID] = p
		}
	}
	return out
}

func (s *Server) resolveAgentProfile(profileID, scope string) *AgentProfile {
	all := s.agentProfilesMap()
	if p := all[strings.TrimSpace(profileID)]; p != nil {
		return p
	}
	sc := strings.ToLower(strings.TrimSpace(scope))
	for _, p := range all {
		if p.Scope == sc {
			return p
		}
	}
	return all["general"]
}

func (s *Server) emitAgentStep(tracker *AgentTracker, phase string, step harnessResearchStep, hop int) {
	if s == nil || s.events == nil || tracker == nil || strings.TrimSpace(tracker.TraceID) == "" {
		return
	}
	s.Emit("agent_step", map[string]any{
		"traceId":   tracker.TraceID,
		"scope":     tracker.Scope,
		"profile":   tracker.ProfileID,
		"phase":     phase, // thinking | tool_start | tool_done
		"hop":       hop,
		"tool":      step.Tool,
		"target":    step.Target,
		"ok":        step.OK,
		"note":      step.Note,
		"elapsedMs": step.ElapsedMs,
		"preview":   step.Preview,
		"diff":      step.Diff,
	})
}

func (s *Server) requestAgentApproval(
	ctx context.Context,
	tracker *AgentTracker,
	toolName string,
	category string,
	target string,
	command string,
	diffPreview string,
	summary string,
) (bool, string) {
	if tracker == nil || !tracker.RequireApproval || strings.TrimSpace(category) == "" {
		return true, ""
	}
	broker := s.approvalBroker()
	if broker.isSessionApproved(tracker.SessionKey, category) {
		return true, ""
	}
	approvalID, ch := broker.register()
	defer broker.cleanup(approvalID)

	if s.events != nil && strings.TrimSpace(tracker.TraceID) != "" {
		s.Emit("agent_approval", map[string]any{
			"traceId":    tracker.TraceID,
			"scope":      tracker.Scope,
			"profile":    tracker.ProfileID,
			"approvalId": approvalID,
			"tool":       toolName,
			"category":   category,
			"target":     target,
			"command":    command,
			"summary":    summary,
			"diff":       diffPreview,
		})
	}

	timer := time.NewTimer(approvalWaitTimeout)
	defer timer.Stop()

	select {
	case dec := <-ch:
		switch strings.ToLower(strings.TrimSpace(dec)) {
		case "allow_once":
			return true, ""
		case "allow_session":
			broker.markSessionApproved(tracker.SessionKey, category)
			return true, ""
		default:
			return false, "用户拒绝执行"
		}
	case <-ctx.Done():
		return false, "已取消"
	case <-timer.C:
		return false, "审批超时（5 分钟未确认）"
	}
}

func agentToolPermitted(perm, toolMode string) bool {
	tm := harnesses.NormalizeToolMode(toolMode)
	if tm == "" {
		tm = "read-only"
	}
	switch strings.ToLower(strings.TrimSpace(perm)) {
	case "", "read":
		return true
	case "write":
		return tm == "workspace-write" || tm == "full-access"
	case "exec":
		return tm == "full-access"
	default:
		return false
	}
}

func (s *Server) buildAgentRuntimeTools(
	ctx context.Context,
	profile *AgentProfile,
	req *AgentRunRequest,
	toolMode string,
) (defs []providers.ToolDef, registry map[string]AgentToolSpec, mcpAliases map[string]mcpToolAlias) {
	registry = map[string]AgentToolSpec{}
	mcpAliases = map[string]mcpToolAlias{}

	addSpec := func(sp AgentToolSpec) {
		if sp.Name == "" || sp.Handler == nil {
			return
		}
		if !agentToolPermitted(sp.Permission, toolMode) {
			return
		}
		registry[sp.Name] = sp
		params := sp.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		if _, ok := params["type"]; !ok {
			params["type"] = "object"
		}
		defs = append(defs, providers.ToolDef{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        sp.Name,
				Description: sp.Description,
				Parameters:  params,
			},
		})
	}

	// 1. Base built-in tools allowed by profile
	for _, sp := range s.buildBuiltinAgentTools(profile.BaseTools, toolMode) {
		addSpec(sp)
	}
	// 1b. Universal interactive software-help & live hand-drawn UI annotation tools (#854)
	for _, sp := range s.buildUIGuideAgentTools() {
		addSpec(sp)
	}
	// 2. Domain-specific tools provided by profile
	if profile.DomainTools != nil {
		for _, sp := range profile.DomainTools(ctx, req) {
			addSpec(sp)
		}
	}
	// 3. Enabled MCP server tools
	if profile.EnableMCP {
		for _, cfg := range settings.Get().MCPServers {
			if !cfg.Enabled {
				continue
			}
			pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			pr := mcpclient.CachedProbe(pCtx, cfg)
			cancel()
			if !pr.OK {
				continue
			}
			for _, mt := range pr.Tools {
				fnName := sanitizeMCPFuncName(cfg.ID, mt.Name)
				mcpAliases[fnName] = mcpToolAlias{ServerID: cfg.ID, ToolName: mt.Name}
				var schemaMap map[string]any
				if len(mt.InputSchema) > 0 {
					_ = json.Unmarshal(mt.InputSchema, &schemaMap)
				}
				if schemaMap == nil {
					schemaMap = map[string]any{"type": "object", "properties": map[string]any{}}
				}
				if _, hasType := schemaMap["type"]; !hasType {
					schemaMap["type"] = "object"
				}
				desc := strings.TrimSpace(mt.Description)
				if desc == "" {
					desc = fmt.Sprintf("MCP 工具 %s/%s", cfg.ID, mt.Name)
				} else {
					desc = fmt.Sprintf("[MCP %s] %s", cfg.ID, desc)
				}
				defs = append(defs, providers.ToolDef{
					Type: "function",
					Function: providers.ToolFunctionDef{
						Name:        fnName,
						Description: desc,
						Parameters:  schemaMap,
					},
				})
			}
		}
	}
	return defs, registry, mcpAliases
}

type parsedAgentToolInvocation struct {
	Name      string
	Args      map[string]any
	MCPServer string
	MCPTool   string
}

func parseFallbackAgentToolCalls(
	rawReply string,
	registry map[string]AgentToolSpec,
	mcpAliases map[string]mcpToolAlias,
) []parsedAgentToolInvocation {
	var out []parsedAgentToolInvocation
	// 1. Parse DSML / <tool_call> / fenced JSON blocks via shared regexes in article_harness_tools.go
	for _, m := range reDSMLInvoke.FindAllStringSubmatch(rawReply, agentMaxToolsPerHop*2) {
		if len(m) < 3 {
			continue
		}
		fn := strings.TrimSpace(m[1])
		args := map[string]any{}
		for _, pm := range reDSMLParam.FindAllStringSubmatch(m[2], 16) {
			if len(pm) < 3 {
				continue
			}
			k := strings.TrimSpace(pm[1])
			v := strings.TrimSpace(pm[2])
			var parsed any
			if json.Unmarshal([]byte(v), &parsed) == nil {
				args[k] = parsed
			} else {
				args[k] = v
			}
		}
		if inv, ok := resolveParsedToolCall(fn, args, registry, mcpAliases); ok {
			out = append(out, inv)
		}
		if len(out) >= agentMaxToolsPerHop {
			return out
		}
	}
	if len(out) > 0 {
		return out
	}

	// 2. Fallback: look for JSON object {"tool":"...", ...} or {"tool_calls":[...]}
	trimmed := strings.TrimSpace(rawReply)
	if strings.Contains(trimmed, `"tool"`) || strings.Contains(trimmed, `"tool_calls"`) {
		var envelope struct {
			Tool      string           `json:"tool"`
			ToolCalls []map[string]any `json:"tool_calls"`
		}
		if unmarshalLooseJSON(trimmed, &envelope) == nil {
			if len(envelope.ToolCalls) > 0 {
				for _, item := range envelope.ToolCalls {
					fn := firstStr(asString(item["tool"]), asString(item["name"]))
					if inv, ok := resolveParsedToolCall(fn, item, registry, mcpAliases); ok {
						out = append(out, inv)
					}
					if len(out) >= agentMaxToolsPerHop {
						break
					}
				}
			} else if envelope.Tool != "" {
				var rawObj map[string]any
				if unmarshalLooseJSON(trimmed, &rawObj) == nil {
					if inv, ok := resolveParsedToolCall(envelope.Tool, rawObj, registry, mcpAliases); ok {
						out = append(out, inv)
					}
				}
			}
		}
	}
	return out
}

func resolveParsedToolCall(
	fn string,
	args map[string]any,
	registry map[string]AgentToolSpec,
	mcpAliases map[string]mcpToolAlias,
) (parsedAgentToolInvocation, bool) {
	fn = strings.TrimSpace(fn)
	if fn == "" {
		return parsedAgentToolInvocation{}, false
	}
	if args == nil {
		args = map[string]any{}
	}
	if alias, ok := mcpAliases[fn]; ok {
		return parsedAgentToolInvocation{
			Name:      "mcp_call",
			Args:      args,
			MCPServer: alias.ServerID,
			MCPTool:   alias.ToolName,
		}, true
	}
	if fn == "mcp_call" {
		srvID := strings.TrimSpace(asString(args["server"]))
		tName := strings.TrimSpace(asString(args["name"]))
		if srvID != "" && tName != "" {
			subArgs, _ := args["arguments"].(map[string]any)
			return parsedAgentToolInvocation{
				Name:      "mcp_call",
				Args:      subArgs,
				MCPServer: srvID,
				MCPTool:   tName,
			}, true
		}
		return parsedAgentToolInvocation{}, false
	}
	if _, ok := registry[fn]; ok {
		return parsedAgentToolInvocation{Name: fn, Args: args}, true
	}
	return parsedAgentToolInvocation{}, false
}

func (s *Server) executeAgentToolInvocation(
	ctx context.Context,
	inv parsedAgentToolInvocation,
	registry map[string]AgentToolSpec,
	req *AgentRunRequest,
	tracker *AgentTracker,
	hop int,
) (output string, refreshTools bool) {
	start := time.Now()
	stepTool := inv.Name
	target := inv.Name
	if inv.Name == "mcp_call" {
		target = inv.MCPServer + "/" + inv.MCPTool
	} else if t := firstStr(asString(inv.Args["path"]), asString(inv.Args["query"]), asString(inv.Args["url"]), asString(inv.Args["id"]), asString(inv.Args["action"]), asString(inv.Args["command"])); t != "" {
		target = t
	}

	s.emitAgentStep(tracker, "tool_start", harnessResearchStep{
		Tool:   stepTool,
		Target: target,
	}, hop)

	var res AgentToolResult
	if inv.Name == "mcp_call" {
		mRes, mErr := s.callConfiguredMCPTool(ctx, inv.MCPServer, inv.MCPTool, inv.Args)
		res = AgentToolResult{
			Target: target,
			OK:     mErr == nil && !mRes.IsError,
		}
		if mErr != nil {
			res.Note = mErr.Error()
			res.Output = fmt.Sprintf("MCP 工具 %s/%s 调用失败：%s", inv.MCPServer, inv.MCPTool, mErr.Error())
		} else if mRes.IsError {
			res.Note = "MCP 返回错误"
			res.Preview = trimStepPreview(mRes.Text)
			res.Output = fmt.Sprintf("MCP 工具 %s/%s 返回错误：\n%s", inv.MCPServer, inv.MCPTool, mRes.Text)
		} else {
			res.Note = fmt.Sprintf("%dms", mRes.ElapsedMs)
			res.Preview = trimStepPreview(mRes.Text)
			res.Output = fmt.Sprintf("MCP 工具 %s/%s 返回结果：\n%s", inv.MCPServer, inv.MCPTool, mRes.Text)
		}
	} else if spec, ok := registry[inv.Name]; ok {
		if spec.ApprovalCategory != "" {
			summary := fmt.Sprintf("执行 %s（%s）", spec.Name, target)
			allowed, reason := s.requestAgentApproval(ctx, tracker, spec.Name, spec.ApprovalCategory, target, asString(inv.Args["command"]), "", summary)
			if !allowed {
				res = AgentToolResult{
					Target: target,
					OK:     false,
					Note:   reason,
					Output: fmt.Sprintf("%s 未执行：%s", spec.Name, reason),
				}
			} else {
				res = spec.Handler(ctx, inv.Args, req, tracker)
			}
		} else {
			res = spec.Handler(ctx, inv.Args, req, tracker)
		}
	} else {
		res = AgentToolResult{
			Target: target,
			OK:     false,
			Note:   "未知工具或当前权限模式下未开放",
			Output: fmt.Sprintf("工具 %q 不可用（未知工具或当前权限模式下禁止调用）", inv.Name),
		}
	}

	if res.Target == "" {
		res.Target = target
	}
	step := harnessResearchStep{
		Tool:      stepTool,
		Target:    res.Target,
		OK:        res.OK,
		Note:      res.Note,
		ElapsedMs: time.Since(start).Milliseconds(),
		Preview:   res.Preview,
		Diff:      res.Diff,
	}
	if tracker != nil {
		tracker.Steps = append(tracker.Steps, step)
		if len(res.Artifacts) > 0 {
			tracker.Artifacts = append(tracker.Artifacts, res.Artifacts...)
		}
	}
	s.emitAgentStep(tracker, "tool_done", step, hop)
	return res.Output, res.RefreshTools
}

func accumulateAgentHopUsage(tracker *AgentTracker, chatRes map[string]any, sys string, msgs []providers.ChatMessage, rawReply string) {
	if tracker == nil {
		return
	}
	tmp := &harnessResearchTracker{Usage: tracker.Usage}
	accumulateHopUsage(tmp, chatRes, sys, msgs, rawReply)
	tracker.Usage = tmp.Usage
}

// applyAgentAttachments injects text file excerpts and multimodal image_url parts
// onto the latest user message, returning whether any image attachment is present (#851).
func applyAgentAttachments(in []providers.ChatMessage, attachments []AgentAttachment) ([]providers.ChatMessage, bool) {
	msgs := append([]providers.ChatMessage(nil), in...)
	if len(attachments) == 0 || len(msgs) == 0 {
		return msgs, false
	}
	const (
		maxAttachments   = 6
		maxTextPerFile   = 16000
		maxTextTotal     = 40000
		maxDataURLBytes  = 8 * 1024 * 1024
	)
	if len(attachments) > maxAttachments {
		attachments = attachments[:maxAttachments]
	}

	var textBlocks []string
	var imageURLs []string
	var imageNames []string
	usedRunes := 0

	for _, att := range attachments {
		name := strings.TrimSpace(att.Name)
		if name == "" {
			name = "attachment"
		}
		kind := strings.ToLower(strings.TrimSpace(att.Kind))
		du := strings.TrimSpace(att.DataURL)
		if (kind == "image" || strings.HasPrefix(strings.ToLower(du), "data:image/")) &&
			strings.HasPrefix(strings.ToLower(du), "data:image/") && len(du) <= maxDataURLBytes {
			imageURLs = append(imageURLs, du)
			imageNames = append(imageNames, name)
			continue
		}
		txt := strings.TrimSpace(att.Text)
		if txt == "" {
			continue
		}
		runes := []rune(txt)
		remain := maxTextTotal - usedRunes
		if remain <= 0 {
			continue
		}
		limit := maxTextPerFile
		if limit > remain {
			limit = remain
		}
		truncatedNote := ""
		if len(runes) > limit {
			txt = string(runes[:limit])
			truncatedNote = fmt.Sprintf(" (已截断，原 %d 字符)", len(runes))
		}
		usedRunes += len([]rune(txt))
		mimeAttr := ""
		if m := strings.TrimSpace(att.MimeType); m != "" {
			mimeAttr = fmt.Sprintf(` mime=%q`, m)
		}
		textBlocks = append(textBlocks, fmt.Sprintf("<attachment name=%q%s%s>\n%s\n</attachment>", name, mimeAttr, truncatedNote, txt))
	}

	if len(textBlocks) == 0 && len(imageURLs) == 0 {
		return msgs, false
	}

	lastIdx := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			lastIdx = i
			break
		}
	}
	if lastIdx < 0 {
		msgs = append(msgs, providers.ChatMessage{Role: "user", Content: "请查看我附加的内容并给出解答或建议。"})
		lastIdx = len(msgs) - 1
	}

	userText := strings.TrimSpace(asString(msgs[lastIdx].Content))
	if userText == "" {
		userText = "请查看我附加的内容并给出解答或建议。"
	}
	if len(textBlocks) > 0 {
		userText = userText + "\n\n【用户附加的文件内容】\n" + strings.Join(textBlocks, "\n\n")
	}
	if len(imageURLs) > 0 {
		parts := make([]map[string]any, 0, len(imageURLs)+1)
		hint := userText
		if len(imageNames) > 0 {
			hint = userText + fmt.Sprintf("\n\n（共附带 %d 张图片：%s）", len(imageURLs), strings.Join(imageNames, "、"))
		}
		parts = append(parts, map[string]any{"type": "text", "text": hint})
		for _, u := range imageURLs {
			parts = append(parts, map[string]any{
				"type":      "image_url",
				"image_url": map[string]any{"url": u},
			})
		}
		msgs[lastIdx].Content = parts
		return msgs, true
	}

	msgs[lastIdx].Content = userText
	return msgs, false
}

// runAgentLoop executes the universal Codex/DSH-style multi-hop Agent loop
// for any registered AgentProfile (#849).
func (s *Server) runAgentLoop(
	ctx context.Context,
	req *AgentRunRequest,
	profile *AgentProfile,
	tracker *AgentTracker,
) (map[string]any, error) {
	sysPrompt := ""
	if profile.BuildSystem != nil {
		var err error
		sysPrompt, err = profile.BuildSystem(ctx, req)
		if err != nil {
			return nil, err
		}
	}
	if parseLiveUISnapshot(req) != nil {
		sysPrompt += uiGuideSystemInstruction()
	}

	toolMode := harnesses.NormalizeToolMode(req.ToolMode)
	if toolMode == "" {
		toolMode = firstStr(profile.DefaultToolMode, "read-only")
	}
	if tracker != nil {
		tracker.ToolMode = toolMode
	}

	maxHops := profile.MaxHops
	if maxHops <= 0 {
		maxHops = agentDefaultMaxHops
	}

	// Filter/apply Skills when enabled by profile
	var skillIDs []string
	if profile.EnableSkills && len(req.SkillIDs) > 0 {
		skillIDs = req.SkillIDs
	}

	msgs, hasImageAtt := applyAgentAttachments(req.Messages, req.Attachments)
	capability := "text"
	if hasImageAtt && (strings.TrimSpace(req.ModelRef) == "" || strings.HasPrefix(strings.TrimSpace(req.ModelRef), "site:")) {
		capability = "vision"
	}

	baseReq := hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      profile.Scene,
		Capability: capability,
		System:     sysPrompt,
		SkillIDs:   skillIDs,
		SessionKey: strings.TrimSpace(req.SessionKey),
		WorkDir:    strings.TrimSpace(req.WorkDir),
		ToolMode:   toolMode,
	}

	toolDefs, registry, mcpAliases := s.buildAgentRuntimeTools(ctx, profile, req, toolMode)
	streamedAny := false

	for hop := 0; hop <= maxHops; hop++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var pruned int
		msgs, pruned = compactToolLoopMessages(msgs, defaultToolLoopRuneBudget)
		if pruned > 0 && tracker != nil {
			tracker.Usage.PrunedToolOutputs += pruned
		}
		if streamedAny && s.events != nil && tracker != nil && strings.TrimSpace(tracker.TraceID) != "" {
			s.Emit("agent_delta", map[string]any{
				"traceId": tracker.TraceID,
				"scope":   tracker.Scope,
				"hop":     hop,
				"reset":   true,
			})
			streamedAny = false
		}

		s.emitAgentStep(tracker, "thinking", harnessResearchStep{
			Tool: "thinking",
			Note: fmt.Sprintf("第 %d 轮推理", hop+1),
		}, hop)

		curReq := baseReq
		curReq.Messages = msgs
		if len(toolDefs) > 0 && hop < maxHops {
			curReq.Tools = toolDefs
		} else if hop == maxHops && hop > 0 {
			curReq.Tools = nil
			curReq.Messages = append(append([]providers.ChatMessage(nil), msgs...), providers.ChatMessage{
				Role:    "user",
				Content: "【系统提示】工具调用轮次已达上限，请直接基于已获取的真实结果给出清晰、完整的最终回答，不要再输出任何工具调用协议标签。",
			})
		}

		if s.events != nil && tracker != nil && strings.TrimSpace(tracker.TraceID) != "" {
			curHop := hop
			curTrace := tracker.TraceID
			curScope := tracker.Scope
			curReq.OnDelta = func(delta string) {
				if delta == "" {
					return
				}
				streamedAny = true
				s.Emit("agent_delta", map[string]any{
					"traceId": curTrace,
					"scope":   curScope,
					"hop":     curHop,
					"delta":   delta,
				})
			}
		}

		chatRes, err := s.executeHostChat(ctx, curReq)
		if err != nil {
			return nil, err
		}
		rawReply, _ := chatRes["text"].(string)
		accumulateAgentHopUsage(tracker, chatRes, curReq.System, msgs, rawReply)

		// Path 1: Native OpenAI tool_calls
		if nativeCalls, ok := chatRes["toolCalls"].([]providers.ToolCall); ok && len(nativeCalls) > 0 && hop < maxHops {
			msgs = append(msgs, providers.ChatMessage{
				Role:      "assistant",
				Content:   rawReply,
				ToolCalls: nativeCalls,
			})
			for i, ntc := range nativeCalls {
				if i >= agentMaxToolsPerHop {
					msgs = append(msgs, providers.ChatMessage{
						Role:       "tool",
						ToolCallID: ntc.ID,
						Name:       ntc.Function.Name,
						Content:    "已达到单轮工具并发上限，请在下一轮继续调用",
					})
					continue
				}
				var argObj map[string]any
				rawArgs := strings.TrimSpace(ntc.Function.Arguments)
				if rawArgs != "" {
					_ = json.Unmarshal([]byte(rawArgs), &argObj)
				}
				inv, valid := resolveParsedToolCall(ntc.Function.Name, argObj, registry, mcpAliases)
				if !valid {
					msgs = append(msgs, providers.ChatMessage{
						Role:       "tool",
						ToolCallID: ntc.ID,
						Name:       ntc.Function.Name,
						Content:    fmt.Sprintf("未知或无权限的工具：%s", ntc.Function.Name),
					})
					continue
				}
				outText, needRefresh := s.executeAgentToolInvocation(ctx, inv, registry, req, tracker, hop)
				if needRefresh {
					toolDefs, registry, mcpAliases = s.buildAgentRuntimeTools(ctx, profile, req, toolMode)
				}
				msgs = append(msgs, providers.ChatMessage{
					Role:       "tool",
					ToolCallID: ntc.ID,
					Name:       ntc.Function.Name,
					Content:    outText,
				})
			}
			continue
		}

		// Path 2: Fallback DSML / JSON tool calls
		if hop < maxHops {
			calls := parseFallbackAgentToolCalls(rawReply, registry, mcpAliases)
			if len(calls) > 0 {
				var resBuf strings.Builder
				resBuf.WriteString("【工具执行结果】\n请结合以下真实返回结果继续回答用户问题；若还需调用工具可继续，否则直接输出最终回复。")
				for idx, inv := range calls {
					outText, needRefresh := s.executeAgentToolInvocation(ctx, inv, registry, req, tracker, hop)
					if needRefresh {
						toolDefs, registry, mcpAliases = s.buildAgentRuntimeTools(ctx, profile, req, toolMode)
					}
					resBuf.WriteString(fmt.Sprintf("\n\n[%d] %s", idx+1, outText))
				}
				msgs = append(msgs,
					providers.ChatMessage{Role: "assistant", Content: rawReply},
					providers.ChatMessage{Role: "user", Content: resBuf.String()},
				)
				continue
			}
		}

		// Finalize clean reply
		cleanText := stripLeakedToolProtocol(rawReply)
		if cleanText == "" {
			cleanText = strings.TrimSpace(rawReply)
		}
		chatRes["text"] = cleanText
		chatRes["content"] = cleanText
		return chatRes, nil
	}

	return nil, bad("工具调用轮次超出上限")
}
