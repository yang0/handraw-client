package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"

	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/skills"
)

type chatHistoryMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Refs    []string `json:"refs,omitempty"`
}

type chatTurnRequest struct {
	SessionID     string               `json:"sessionId"`
	Messages      []chatHistoryMessage `json:"messages"`
	TextModelRef  string               `json:"textModelRef"`
	ImageModelRef string               `json:"imageModelRef"`
	SkillIDs      []string             `json:"skillIds"`
	DirectPrompt  bool                 `json:"directPrompt"`
	Refs          []string             `json:"refs"`
	Resolution    string               `json:"resolution"`
	Ratio         string               `json:"ratio"`
	Confirmed     bool                 `json:"confirmed"`
}

type chatToolTrace struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Summary string `json:"summary"`
	OK      bool   `json:"ok"`
}

type chatTurnResponse struct {
	OK             bool                  `json:"ok"`
	Reply          string                `json:"reply"`
	Source         string                `json:"source"`
	TextModel      string                `json:"textModel"`
	ImageModel     string                `json:"imageModel"`
	UsedSkills     []map[string]string   `json:"usedSkills"`
	ToolCalls      []chatToolTrace       `json:"toolCalls"`
	Runs           []any                 `json:"runs"`
	Usage          *providers.TokenUsage `json:"usage,omitempty"`
	PendingConfirm map[string]any        `json:"pendingConfirm,omitempty"`
	SkillsChanged  bool                  `json:"skillsChanged"`
	PluginsChanged bool                  `json:"pluginsChanged"`
}

var chatToolLabels = map[string]string{
	"search_resources":      "检索本地画风与图型库",
	"generate_images":       "提交生图任务",
	"list_skills":           "查看已安装 Skill",
	"install_skill":         "安装 Skill",
	"update_skill":          "更新 Skill",
	"remove_skill":          "卸载 Skill",
	"list_plugins":          "查看已安装插件",
	"search_market_plugins": "搜索插件市场",
	"install_plugin":        "安装插件",
}

func (s *Server) chatTurn(w http.ResponseWriter, r *http.Request) (any, error) {
	var req chatTurnRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Messages) == 0 {
		return nil, bad("请输入要发送的内容")
	}

	st := settings.Get()
	imageModelRef := strings.TrimSpace(req.ImageModelRef)
	if imageModelRef == "" {
		imageModelRef = strings.TrimSpace(st.DefaultModel)
	}
	if imageModelRef == "" {
		imageModelRef = DefaultSiteImageModelRef
	}
	// Keep empty when caller doesn't force a resolution so site models automatically
	// resolve to their first verified specification (e.g. 1k for gpt-image-2.5) (#61).
	resolution := strings.TrimSpace(req.Resolution)
	defaultRatio := firstStr(strings.TrimSpace(req.Ratio), "3:4")

	// Locate last user message & detect explicit /skill-id invocation.
	lastUserIdx := -1
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 {
		return nil, bad("请输入要发送的内容")
	}
	lastUserText := strings.TrimSpace(req.Messages[lastUserIdx].Content)
	if lastUserText == "" {
		if len(req.Refs) > 0 || len(req.Messages[lastUserIdx].Refs) > 0 {
			lastUserText = "请查看我发送的参考图"
		} else {
			return nil, bad("请输入要发送的内容")
		}
	}

	allSkills, _ := s.skillsManager().List()
	activeSkills, invokedSkillID, cleanedUserText := resolveActiveSkills(allSkills, req.SkillIDs, lastUserText)
	if req.DirectPrompt {
		filtered := make([]skills.Skill, 0, len(activeSkills))
		for _, sk := range activeSkills {
			if sk.Builtin || sk.ID == skills.BuiltinHandrawSkillID {
				continue
			}
			filtered = append(filtered, sk)
		}
		activeSkills = filtered
		if invokedSkillID == skills.BuiltinHandrawSkillID {
			invokedSkillID = ""
		}
	}

	usedSkills := make([]map[string]string, 0, len(activeSkills))
	for _, sk := range activeSkills {
		usedSkills = append(usedSkills, map[string]string{"id": sk.ID, "name": sk.Name})
	}

	resp := &chatTurnResponse{
		OK:         true,
		ImageModel: imageModelRef,
		UsedSkills: usedSkills,
		ToolCalls:  []chatToolTrace{},
		Runs:       []any{},
	}

	// Quick direct slash commands work in both online and offline modes.
	if handled, err := s.handleChatSlashCommand(r.Context(), lastUserText, resp); handled {
		if err != nil {
			return nil, err
		}
		resp.Source = "local"
		return resp, nil
	}

	route, err := resolveAIRouteForScene("text", "chat", req.TextModelRef)
	if err != nil {
		return nil, err
	}

	if route.Mode == "harness" {
		p, _ := s.pack()
		snap := s.communityCatalog(r.Context(), false)
		sysPrompt := buildChatSystemPrompt(p, snap, activeSkills, invokedSkillID, req.DirectPrompt)
		_, textOnlyMsgs, localRefPaths, _ := buildChatTurnMessages(sysPrompt, req.Messages, lastUserIdx, cleanedUserText, defaultRatio, req.Refs, false)
		if len(localRefPaths) > 0 {
			hMsgs := make([]harnesses.Message, 0, len(textOnlyMsgs))
			for _, m := range textOnlyMsgs {
				txt, _ := m.Content.(string)
				hMsgs = append(hMsgs, harnesses.Message{Role: m.Role, Content: txt})
			}
			if hRes, hErr := harnesses.Chat(r.Context(), route.Harness, harnesses.ChatRequest{
				Messages: hMsgs,
				Images:   localRefPaths,
				Model:    route.HarnessSubModel,
			}); hErr == nil {
				resp.Source = "harness"
				resp.TextModel = "harness:" + route.Harness.ID
				resp.Reply = strings.TrimSpace(hRes.Text)
				return resp, nil
			}
		}
		res, err := s.callHarnessText(r.Context(), route, textOnlyMsgs, false)
		if err != nil {
			return nil, err
		}
		resp.Source = "harness"
		resp.TextModel = "harness:" + route.Harness.ID
		resp.Reply = strings.TrimSpace(res.Text)
		return resp, nil
	}

	var tp settings.Provider
	var textModel string
	useSiteAI := false
	hasTextProvider := false
	switch route.Mode {
	case "provider":
		tp, textModel, hasTextProvider = route.Provider, route.Model, true
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		useSiteAI = true
	default:
		if s.Site.LoggedIn() {
			useSiteAI = true
		} else if p, m, ok := findTextProviderFor("text"); ok {
			tp, textModel, hasTextProvider = p, m, true
		}
	}

	effectiveToolRefs := resolveEffectiveChatToolRefs(req.Messages, lastUserIdx, req.Refs)
	execCtx := &chatExecContext{
		srv:           s,
		imageModelRef: imageModelRef,
		resolution:    resolution,
		defaultRatio:  defaultRatio,
		directPrompt:  req.DirectPrompt,
		refs:          effectiveToolRefs,
		confirmed:     req.Confirmed,
		resp:          resp,
	}

	if useSiteAI || hasTextProvider {
		if useSiteAI {
			resp.Source = "site"
			resp.TextModel = "site:text"
		} else {
			resp.Source = "provider"
			resp.TextModel = tp.ID + ":" + textModel
		}
		p, _ := s.pack()
		snap := s.communityCatalog(r.Context(), false)
		sysPrompt := buildChatSystemPrompt(p, snap, activeSkills, invokedSkillID, req.DirectPrompt)
		visionMsgs, textFallbackMsgs, _, hasVisionImages := buildChatTurnMessages(sysPrompt, req.Messages, lastUserIdx, cleanedUserText, defaultRatio, req.Refs, true)
		msgs := visionMsgs
		visionActive := hasVisionImages

		tools := chatAgentToolDefs(req.DirectPrompt)
		cacheKey := "handraw-chat:" + firstStr(strings.TrimSpace(req.SessionID), "default")
		if req.DirectPrompt {
			cacheKey += ":direct"
		}
		addUsage := func(u *providers.TokenUsage) {
			if u == nil {
				return
			}
			if resp.Usage == nil {
				resp.Usage = &providers.TokenUsage{}
			}
			resp.Usage.InputTokens += u.InputTokens
			resp.Usage.OutputTokens += u.OutputTokens
			resp.Usage.CacheReadTokens += u.CacheReadTokens
			resp.Usage.CacheWriteTokens += u.CacheWriteTokens
			resp.Usage.TotalTokens += u.TotalTokens
		}

		callModelStep := func(curMsgs []providers.ChatMessage, useVision bool) (providers.ChatTurnResult, error) {
			if useSiteAI {
				capMode := "text"
				if useVision {
					capMode = "vision"
				}
				siteRes, err := s.Site.AIChat(r.Context(), site.AIChatRequest{
					Capability:   capMode,
					Messages:     curMsgs,
					Tools:        tools,
					ToolChoice:   "auto",
					FeatureScope: "client_chat",
				})
				if err != nil {
					return providers.ChatTurnResult{}, err
				}
				var out providers.ChatTurnResult
				out.Content = siteRes.Content
				out.Usage = providers.ExtractTokenUsage(siteRes.Usage)
				for _, tc := range siteRes.ToolCalls {
					var ptc providers.ToolCall
					ptc.ID = tc.ID
					ptc.Type = tc.Type
					ptc.Function.Name = tc.Function.Name
					ptc.Function.Arguments = tc.Function.Arguments
					out.ToolCalls = append(out.ToolCalls, ptc)
				}
				return out, nil
			}
			return providers.ChatWithToolsCached(r.Context(), tp, textModel, curMsgs, tools, cacheKey)
		}

		for step := 0; step < 6; step++ {
			turnRes, turnErr := callModelStep(msgs, visionActive)
			if turnErr != nil && step == 0 && visionActive && isVisionUnsupportedErr(turnErr) {
				// Model/relay rejected multimodal image_url parts -> gracefully fall back
				// to text-only with an honest note so the AI never hallucinates seeing the image (#394).
				msgs = textFallbackMsgs
				visionActive = false
				turnRes, turnErr = callModelStep(msgs, false)
			}
			if turnErr != nil {
				return nil, turnErr
			}
			addUsage(turnRes.Usage)
			if len(turnRes.ToolCalls) == 0 {
				resp.Reply = strings.TrimSpace(turnRes.Content)
				if resp.Reply == "" && len(resp.Runs) > 0 {
					resp.Reply = "已按你的要求提交生图任务，图像完成后会在下方自动显影。"
				}
				s.refreshChatRuns(resp)
				return resp, nil
			}
			msgs = append(msgs, providers.ChatMessage{
				Role:      "assistant",
				Content:   turnRes.Content,
				ToolCalls: turnRes.ToolCalls,
			})
			allGenOK := len(turnRes.ToolCalls) > 0
			for _, tc := range turnRes.ToolCalls {
				toolOut, trace := execCtx.runTool(r.Context(), tc.Function.Name, tc.Function.Arguments)
				resp.ToolCalls = append(resp.ToolCalls, trace)
				if tc.Function.Name != "generate_images" || !trace.OK {
					allGenOK = false
				}
				msgs = append(msgs, providers.ChatMessage{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Function.Name,
					Content:    toolOut,
				})
			}
			// Fast-finish after successful generate_images tool call(s) to avoid
			// a redundant 2nd text LLM round-trip and extra AI billing (#64).
			if allGenOK && (len(resp.Runs) > 0 || resp.PendingConfirm != nil) {
				p, _ := s.pack()
				resp.Reply = s.buildChatGenerateSummary(r.Context(), p, turnRes.Content, execCtx.lastGenTitle, execCtx.lastGenItems, imageModelRef, resp.PendingConfirm, execCtx.directPrompt)
				s.refreshChatRuns(resp)
				return resp, nil
			}
		}
		if resp.Reply == "" {
			resp.Reply = "已完成相关操作，请查看上方执行结果。"
		}
		s.refreshChatRuns(resp)
		return resp, nil
	}

	// Fallback when no third-party OpenAI text model is configured:
	// still support direct skill install, plugin search/install, and chat-to-draw!
	resp.Source = "local"
	resp.TextModel = "site:auto"
	out, err := s.handleChatWithoutTextProvider(r.Context(), cleanedUserText, execCtx)
	if err == nil && out != nil {
		s.refreshChatRuns(out)
	}
	return out, err
}

func resolveEffectiveChatToolRefs(messages []chatHistoryMessage, lastUserIdx int, reqRefs []string) []string {
	if len(reqRefs) > 0 {
		return reqRefs
	}
	if lastUserIdx >= 0 && lastUserIdx < len(messages) && len(messages[lastUserIdx].Refs) > 0 {
		return messages[lastUserIdx].Refs
	}
	// If the user uploaded reference image(s) in a recent turn and now asks to generate based on them,
	// inherit the most recent user message's refs so generate_images can use them seamlessly (#394).
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" && len(messages[i].Refs) > 0 {
			return messages[i].Refs
		}
	}
	return nil
}

func isVisionUnsupportedErr(err error) bool {
	if err == nil {
		return false
	}
	var pe *providers.APIError
	if errors.As(err, &pe) {
		return pe.Status == http.StatusBadRequest || pe.Status == http.StatusUnprocessableEntity
	}
	var se *site.APIError
	if errors.As(err, &se) {
		return se.Status == http.StatusBadRequest || se.Status == http.StatusUnprocessableEntity || se.Status == http.StatusForbidden
	}
	return false
}

// buildChatTurnMessages constructs multimodal (image_url) messages and text-only fallback
// messages from chat history, attaching up to 4 deduplicated reference images prioritized
// from the latest user turn backward so follow-up turns still see previously sent photos (#394).
func buildChatTurnMessages(
	sysPrompt string,
	reqMessages []chatHistoryMessage,
	lastUserIdx int,
	cleanedUserText string,
	defaultRatio string,
	reqRefs []string,
	addFallbackWarning bool,
) (visionMsgs []providers.ChatMessage, textFallbackMsgs []providers.ChatMessage, allLocalPaths []string, hasVisionImages bool) {
	start := 0
	if len(reqMessages) > 20 {
		start = len(reqMessages) - 20
	}

	// Collect per-message image dataURLs with a total cap of 4 images, newest user turn first.
	const maxChatImages = 4
	perMsgDataURLs := make([][]string, len(reqMessages))
	seenGlobal := map[string]bool{}
	totalEncoded := 0
	for i := len(reqMessages) - 1; i >= start && totalEncoded < maxChatImages; i-- {
		if strings.TrimSpace(reqMessages[i].Role) != "user" {
			continue
		}
		var rawRefs []string
		if i == lastUserIdx && len(reqRefs) > 0 {
			rawRefs = append(rawRefs, reqRefs...)
		}
		if len(reqMessages[i].Refs) > 0 {
			rawRefs = append(rawRefs, reqMessages[i].Refs...)
		}
		if len(rawRefs) == 0 {
			continue
		}
		remaining := maxChatImages - totalEncoded
		dus, lps := encodeRefThumbnails(rawRefs, remaining, 1024, 82)
		for k, du := range dus {
			lp := lps[k]
			key := strings.ToLower(lp)
			if seenGlobal[key] {
				continue
			}
			seenGlobal[key] = true
			perMsgDataURLs[i] = append(perMsgDataURLs[i], du)
			allLocalPaths = append(allLocalPaths, lp)
			totalEncoded++
			if totalEncoded >= maxChatImages {
				break
			}
		}
	}
	hasVisionImages = totalEncoded > 0

	visionMsgs = make([]providers.ChatMessage, 0, len(reqMessages)+2)
	textFallbackMsgs = make([]providers.ChatMessage, 0, len(reqMessages)+2)
	visionMsgs = append(visionMsgs, providers.ChatMessage{Role: "system", Content: sysPrompt})
	textFallbackMsgs = append(textFallbackMsgs, providers.ChatMessage{Role: "system", Content: sysPrompt})

	for i := start; i < len(reqMessages); i++ {
		m := reqMessages[i]
		role := strings.TrimSpace(m.Role)
		if role != "user" && role != "assistant" {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content == "" && len(perMsgDataURLs[i]) == 0 {
			continue
		}
		if content == "" && role == "user" && len(perMsgDataURLs[i]) > 0 {
			content = "请查看我发送的参考图"
		}
		if i == lastUserIdx && cleanedUserText != "" {
			content = cleanedUserText
		}

		visionText := content
		fallbackText := content
		if i == lastUserIdx {
			var vHints []string
			var fbHints []string
			if defaultRatio != "" && defaultRatio != "3:4" {
				vHints = append(vHints, "默认比例 "+defaultRatio)
				fbHints = append(fbHints, "默认比例 "+defaultRatio)
			}
			if hasVisionImages {
				vHints = append(vHints, fmt.Sprintf("已附带参考图 %d 张，请结合真实图片画面内容回答", totalEncoded))
				if addFallbackWarning {
					fbHints = append(fbHints, fmt.Sprintf("系统提示：用户附带了 %d 张参考图，但当前所选文字模型不支持视觉识图未能收到图片像素内容；调用 generate_images 生图时仍可传递垫图，请如实告知用户无法看清图片并建议切换支持识图的模型，严禁编造画面内容", totalEncoded))
				}
			}
			if len(vHints) > 0 {
				visionText += "\n\n[" + strings.Join(vHints, "，") + "]"
			}
			if len(fbHints) > 0 {
				fallbackText += "\n\n[" + strings.Join(fbHints, "，") + "]"
			}
		}

		if role == "user" && len(perMsgDataURLs[i]) > 0 {
			parts := make([]any, 0, 1+len(perMsgDataURLs[i]))
			parts = append(parts, map[string]any{"type": "text", "text": visionText})
			for _, du := range perMsgDataURLs[i] {
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": du},
				})
			}
			visionMsgs = append(visionMsgs, providers.ChatMessage{Role: role, Content: parts})
		} else {
			visionMsgs = append(visionMsgs, providers.ChatMessage{Role: role, Content: visionText})
		}
		textFallbackMsgs = append(textFallbackMsgs, providers.ChatMessage{Role: role, Content: fallbackText})
	}
	return visionMsgs, textFallbackMsgs, allLocalPaths, hasVisionImages
}

func (s *Server) refreshChatRuns(resp *chatTurnResponse) {
	if resp == nil || len(resp.Runs) == 0 || s.DB == nil {
		return
	}
	for i, rObj := range resp.Runs {
		b, err := json.Marshal(rObj)
		if err != nil {
			continue
		}
		var meta struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(b, &meta) == nil && meta.ID != "" {
			if fresh, err := s.DB.GetRun(meta.ID); err == nil && fresh.ID != "" {
				resp.Runs[i] = fresh
			}
		}
	}
}

func (s *Server) buildChatGenerateSummary(ctx context.Context, p *resources.Pack, modelContent, title string, items []map[string]any, modelRef string, pendingConfirm map[string]any, directPrompt bool) string {
	if pendingConfirm != nil {
		return "本次生图预计费用超过了你设置的确认阈值，请点击下方「确认继续生成」。"
	}
	if txt := strings.TrimSpace(modelContent); txt != "" {
		return txt
	}
	if len(items) == 0 {
		return "已提交生图任务，图像完成后会在下方实时显影。"
	}
	if directPrompt {
		var sb strings.Builder
		if len(items) == 1 {
			it := items[0]
			sb.WriteString("已开启 **⚡ 提示词直出模式**（未调用手绘 Skill），生图任务已提交，图像正在下方实时绘制。\n\n")
			if ratio := strings.TrimSpace(fmt.Sprint(it["ratio"])); ratio != "" && ratio != "<nil>" {
				sb.WriteString("- **比例**：" + ratio + "\n")
			}
			if pr := firstStr(strings.TrimSpace(fmt.Sprint(it["prompt"])), strings.TrimSpace(fmt.Sprint(it["theme"]))); pr != "" && pr != "<nil>" {
				sb.WriteString("- **直出提示词**：" + firstNRunes(strings.ReplaceAll(pr, "\n", " "), 120) + "\n")
			}
			return strings.TrimSpace(sb.String())
		}
		sb.WriteString(fmt.Sprintf("已按 **⚡ 提示词直出模式**（未调用手绘 Skill）提交 **%d 张**生图任务，图像正在下方实时绘制。\n\n", len(items)))
		for i, it := range items {
			pr := firstStr(strings.TrimSpace(fmt.Sprint(it["prompt"])), strings.TrimSpace(fmt.Sprint(it["theme"])))
			if pr == "<nil>" {
				pr = ""
			}
			sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, firstNRunes(strings.ReplaceAll(pr, "\n", " "), 80)))
		}
		return strings.TrimSpace(sb.String())
	}
	snap := s.communityCatalog(ctx, false)
	styleLabel := func(id string) string {
		id = strings.TrimSpace(id)
		if id == "" {
			return "-"
		}
		if st, ok := resolveStyleFromSnapshot(p, snap, id); ok {
			if nm := firstStr(st.NameZh, st.GenerationName); nm != "" {
				return id + " " + nm
			}
		}
		return id
	}
	layoutLabel := func(id string) string {
		id = strings.TrimSpace(id)
		if id == "" {
			return ""
		}
		if p != nil {
			if l, ok := p.Layout(id); ok && strings.TrimSpace(l.Name) != "" {
				return id + " " + strings.TrimSpace(l.Name)
			}
		}
		return id
	}
	colorLabel := func(id string) string {
		id = strings.TrimSpace(id)
		if id == "" {
			return ""
		}
		if p != nil {
			for _, c := range p.Colors {
				if strings.EqualFold(c.ID, id) && strings.TrimSpace(c.NameZh) != "" {
					return c.ID + " " + strings.TrimSpace(c.NameZh)
				}
			}
		}
		return id
	}

	var sb strings.Builder
	title = strings.TrimSpace(title)
	if len(items) == 1 {
		it := items[0]
		sb.WriteString("生图任务已提交，图像正在下方实时绘制并自动显影。\n\n")
		sb.WriteString("**本次方案**\n")
		sb.WriteString("- **画风**：" + styleLabel(fmt.Sprint(it["style"])) + "\n")
		if lay := layoutLabel(fmt.Sprint(it["layout"])); lay != "" {
			sb.WriteString("- **图型**：" + lay + "\n")
		}
		if col := colorLabel(fmt.Sprint(it["color"])); col != "" {
			sb.WriteString("- **主题色**：" + col + "\n")
		}
		if ratio := strings.TrimSpace(fmt.Sprint(it["ratio"])); ratio != "" {
			sb.WriteString("- **比例**：" + ratio + "\n")
		}
		if copyTxt := strings.TrimSpace(fmt.Sprint(it["text"])); copyTxt != "" {
			cleanCopy := strings.ReplaceAll(copyTxt, "\n", " / ")
			sb.WriteString("- **文案**：" + cleanCopy + "\n")
		}
		return strings.TrimSpace(sb.String())
	}

	if title != "" {
		sb.WriteString(fmt.Sprintf("已提交 **%d 张**「%s」生图任务，图像正在下方实时绘制并自动显影。\n\n", len(items), title))
	} else {
		sb.WriteString(fmt.Sprintf("已提交 **%d 张**生图任务，图像正在下方实时绘制并自动显影。\n\n", len(items)))
	}
	for i, it := range items {
		var meta []string
		meta = append(meta, styleLabel(fmt.Sprint(it["style"])))
		if lay := layoutLabel(fmt.Sprint(it["layout"])); lay != "" {
			meta = append(meta, lay)
		}
		if col := colorLabel(fmt.Sprint(it["color"])); col != "" {
			meta = append(meta, col)
		}
		line := fmt.Sprintf("%d. **%s**", i+1, strings.Join(meta, " · "))
		if copyTxt := strings.TrimSpace(fmt.Sprint(it["text"])); copyTxt != "" {
			line += " — 文案：「" + strings.ReplaceAll(copyTxt, "\n", " / ") + "」"
		} else if th := firstNRunes(fmt.Sprint(it["theme"]), 36); th != "" {
			line += " — " + th
		}
		sb.WriteString(line + "\n")
	}
	return strings.TrimSpace(sb.String())
}

func resolveActiveSkills(all []skills.Skill, explicitIDs []string, userText string) ([]skills.Skill, string, string) {
	byID := map[string]skills.Skill{}
	for _, sk := range all {
		byID[sk.ID] = sk
	}

	invokedID := ""
	cleaned := userText
	if strings.HasPrefix(userText, "/") {
		fields := strings.SplitN(userText[1:], " ", 2)
		cand := skills.SanitizeID(fields[0])
		if _, ok := byID[cand]; ok {
			invokedID = cand
			if len(fields) > 1 && strings.TrimSpace(fields[1]) != "" {
				cleaned = strings.TrimSpace(fields[1])
			} else {
				cleaned = "请按技能「" + byID[cand].Name + "」的规范开始协助我。"
			}
		}
	}

	seen := map[string]bool{}
	var active []skills.Skill
	add := func(id string) {
		id = skills.SanitizeID(id)
		if id == "" || seen[id] {
			return
		}
		if sk, ok := byID[id]; ok {
			seen[id] = true
			active = append(active, sk)
		}
	}

	if invokedID != "" {
		add(invokedID)
	}
	if explicitIDs != nil {
		for _, id := range explicitIDs {
			add(id)
		}
	} else {
		for _, sk := range all {
			if sk.Enabled {
				add(sk.ID)
			}
		}
	}
	if len(active) > 6 {
		active = active[:6]
	}
	return active, invokedID, cleaned
}

func buildCompactCatalogBlock(p *resources.Pack, snap communityCatalogSnapshot) string {
	if p == nil && len(snap.Styles) == 0 && len(snap.Layouts) == 0 {
		return ""
	}
	var sections []string
	// Merge online exclusive/community overrides over static pack entries (#212).
	overriddenStyles := map[string]bool{}
	var mergedStyles []resources.Style
	for _, st := range snap.Styles {
		k := strings.ToUpper(strings.TrimSpace(st.Number))
		if k == "" || overriddenStyles[k] {
			continue
		}
		overriddenStyles[k] = true
		mergedStyles = append(mergedStyles, st)
	}
	if p != nil {
		for _, st := range p.Styles {
			k := strings.ToUpper(strings.TrimSpace(st.Number))
			if k == "" || overriddenStyles[k] {
				continue
			}
			mergedStyles = append(mergedStyles, st)
		}
	}
	if len(mergedStyles) > 0 {
		sort.Slice(mergedStyles, func(i, j int) bool { return mergedStyles[i].Number < mergedStyles[j].Number })
		parts := make([]string, 0, len(mergedStyles))
		for _, st := range mergedStyles {
			nm := firstStr(st.NameZh, st.GenerationName)
			nm = strings.ReplaceAll(strings.TrimSpace(nm), "|", " ")
			if len([]rune(nm)) > 24 {
				nm = string([]rune(nm)[:24])
			}
			if (st.Source == "exclusive" || st.Source == "community") && !st.Unlocked && !st.IsMine {
				nm += "(需解锁)"
			}
			parts = append(parts, st.Number+":"+nm)
		}
		sections = append(sections, "可选画风编号（generate_images 的 style 必须从此目录挑选；未指定时优先选免费画风，不要默认挑标有「需解锁」的画风）：\n"+strings.Join(parts, "|"))
	}
	overriddenLayouts := map[string]bool{}
	var mergedLayouts []resources.Layout
	for _, l := range snap.Layouts {
		k := strings.ToUpper(strings.TrimSpace(l.ID))
		if k == "" || overriddenLayouts[k] {
			continue
		}
		overriddenLayouts[k] = true
		mergedLayouts = append(mergedLayouts, l)
	}
	if p != nil {
		for _, l := range p.Layouts {
			k := strings.ToUpper(strings.TrimSpace(l.ID))
			if k == "" || overriddenLayouts[k] {
				continue
			}
			mergedLayouts = append(mergedLayouts, l)
		}
	}
	if len(mergedLayouts) > 0 {
		sort.Slice(mergedLayouts, func(i, j int) bool { return mergedLayouts[i].ID < mergedLayouts[j].ID })
		parts := make([]string, 0, len(mergedLayouts))
		for _, l := range mergedLayouts {
			nm := strings.ReplaceAll(strings.TrimSpace(l.Name), "|", " ")
			if len([]rune(nm)) > 18 {
				nm = string([]rune(nm)[:18])
			}
			parts = append(parts, l.ID+":"+nm)
		}
		sections = append(sections, "可选图型编号（layout，纯意境自由构图或纯图模式可留空）：\n"+strings.Join(parts, "|"))
	}
	if p != nil && len(p.Colors) > 0 {
		items := append([]resources.Color(nil), p.Colors...)
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		parts := make([]string, 0, len(items))
		for _, c := range items {
			nm := strings.ReplaceAll(strings.TrimSpace(c.NameZh), "|", " ")
			if len([]rune(nm)) > 12 {
				nm = string([]rune(nm)[:12])
			}
			parts = append(parts, c.ID+":"+nm)
		}
		sections = append(sections, "可选主题色编号（color，可选）：\n"+strings.Join(parts, "|"))
	}
	if p != nil && len(p.Tones) > 0 {
		items := append([]resources.Tone(nil), p.Tones...)
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		parts := make([]string, 0, len(items))
		for _, t := range items {
			nm := strings.ReplaceAll(strings.TrimSpace(t.NameZh), "|", " ")
			if len([]rune(nm)) > 12 {
				nm = string([]rune(nm)[:12])
			}
			parts = append(parts, t.ID+":"+nm)
		}
		sections = append(sections, "可选影调编号：\n"+strings.Join(parts, "|"))
	}
	return strings.Join(sections, "\n\n")
}

// buildChatSystemPrompt keeps the static rules and sorted Handraw resource catalog
// byte-identical at the start of the system message to maximize upstream relay
// Prompt Cache hit rates across turns and tool-call steps (#61).
func buildChatSystemPrompt(p *resources.Pack, snap communityCatalogSnapshot, activeSkills []skills.Skill, invokedID string, directPrompt bool) string {
	var sb strings.Builder
	if directPrompt {
		sb.WriteString(`你是「手绘风」桌面工作台的 AI 会话助手。
当前会话已开启「⚡ 提示词直出模式（未调用手绘 Skill）」。
你可以：
1. 与用户自然聊天、讨论提示词、润色/翻译外部提示词或回答问题。
2. 当用户贴入外部提示词并要求生图、或明确想画图时，直接调用 generate_images 提交生图任务（支持单图和最多 12 张多图）。
3. 当用户想安装、创建、查看或卸载 Skill / 插件时，主动调用对应工具完成。

重要约定（提示词直出模式）：
- 不要套用、不要擅自附加任何手绘风画风编号（如 FA-xxx）、图型编号（如 SC-xxx）或主题色配方。
- 调用 generate_images 时，请把将直接发给生图模型的完整提示词填入 items[].prompt（若用户直接给出了完整外部提示词且未要求大幅改写，请尽量原样保留）。
- 默认比例为 3:4（除非用户在消息中另有要求）。
- 如果用户只是普通聊天、问问题或探讨方案，直接文字回复，不要误调用生图工具。
- 回复简洁清晰，使用中文 Markdown 排版。`)
	} else {
		sb.WriteString(`你是「手绘风」桌面工作台的 AI 会话助手，类似 Codex / DSH 的对话式智能工作台。
你可以：
1. 与用户自然聊天、讨论选题、润色文案、编写提示词或回答问题。
2. 当用户明确想画图、生图、出系列图/海报/配图时，直接从下方内置的手绘风目录挑选合适编号，一步调用 generate_images 提交生图任务（支持单图和最多 12 张多图），无需让用户手动切换页面。
3. 当用户想安装、创建、查看或卸载 Skill 时，主动调用 list_skills / install_skill / remove_skill 工具完成。
4. 当用户想查找或安装插件时，主动调用 list_plugins / search_market_plugins / install_plugin 工具完成。

重要约定：
- 如果用户只是普通聊天、问问题或探讨方案，直接文字回复，不要误调用生图工具。
- 生图时请优先直接从下方目录选定 style / layout / color 编号并立即调用 generate_images；不要反复调用 search_resources（仅在确需查某画风特征细节时最多调用 1-2 次）。
- 默认比例为 3:4（除非用户在消息中另有要求或指明海报 9:16 / 横版等）。
- 用户以中文提出需求且未明确要求英文或双语时，海报/图文模式的 items[].text 必须全部使用简体中文文案（不要擅自在主标题前加英文大字）；海报/社媒卡模式务必把需要呈现在画面中的中文文案完整填入 items[].text。
- 回复简洁清晰，使用中文 Markdown 排版。`)

		if catalog := buildCompactCatalogBlock(p, snap); catalog != "" {
			sb.WriteString("\n\n## Handraw 本地视觉资源目录（直接选编号即可）\n\n")
			sb.WriteString(catalog)
		}
	}

	if len(activeSkills) > 0 {
		sorted := append([]skills.Skill(nil), activeSkills...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
		sb.WriteString("\n\n## 当前会话已启用的 Skills\n")
		if invokedID != "" {
			sb.WriteString(fmt.Sprintf("注意：用户本次消息通过 `/%s` 显式调用了该 Skill，请优先严格遵循其指令。\n", invokedID))
		}
		for _, sk := range sorted {
			body := strings.TrimSpace(sk.Body)
			runes := []rune(body)
			limit := 2600
			if sk.Builtin || sk.ID == skills.BuiltinHandrawSkillID {
				limit = 6000
			}
			if len(runes) > limit {
				body = string(runes[:limit]) + "\n...(已截断)"
			}
			sb.WriteString(fmt.Sprintf("\n### Skill: %s (id: %s)\n", sk.Name, sk.ID))
			if sk.Description != "" {
				sb.WriteString("简介：" + sk.Description + "\n")
			}
			sb.WriteString(body + "\n")
		}
	}
	return sb.String()
}

func chatAgentToolDefs(directPrompt bool) []providers.ToolDef {
	var defs []providers.ToolDef
	if directPrompt {
		defs = append(defs, providers.ToolDef{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        "generate_images",
				Description: "使用用户当前选择的生图模型按「提示词直出」方式提交单张或多张（最多12张）生图任务，不调用手绘 Skill，将 prompt 原样传给生图模型。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"title": map[string]any{"type": "string", "description": "本次创作简短标题"},
						"ratio": map[string]any{"type": "string", "description": "默认画面比例，如 3:4、1:1、4:3、16:9、9:16"},
						"items": map[string]any{
							"type":        "array",
							"description": "要生成的画面列表（1~12 张）",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"prompt": map[string]any{"type": "string", "description": "直接发送给生图模型的完整提示词（原样透传，不加手绘风画风编号）"},
									"theme":  map[string]any{"type": "string", "description": "可选：简短标题或摘要"},
									"ratio":  map[string]any{"type": "string", "description": "单张比例，可省略继承默认"},
								},
								"required": []string{"prompt"},
							},
						},
					},
					"required": []string{"items"},
				},
			},
		})
	} else {
		defs = append(defs,
			providers.ToolDef{
				Type: "function",
				Function: providers.ToolFunctionDef{
					Name:        "search_resources",
					Description: "搜索本地手绘风资源包中的画风(styles)、图型(layouts)、主题色(colors)或影调(tones)，返回编号和中文名称。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"kind":  map[string]any{"type": "string", "enum": []string{"styles", "layouts", "colors", "tones"}},
							"query": map[string]any{"type": "string", "description": "搜索关键词，可留空返回热门示例"},
							"limit": map[string]any{"type": "integer", "description": "返回条数，默认 10"},
						},
						"required": []string{"kind"},
					},
				},
			},
			providers.ToolDef{
				Type: "function",
				Function: providers.ToolFunctionDef{
					Name:        "generate_images",
					Description: "使用用户当前选择的生图模型提交单张或多张（最多12张）手绘风生图任务。图像会在聊天界面实时显影。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title": map[string]any{"type": "string", "description": "本次创作简短标题"},
							"mode":  map[string]any{"type": "string", "enum": []string{"graphic-text", "pure-image", "poster"}},
							"ratio": map[string]any{"type": "string", "description": "默认画面比例，如 3:4、1:1、4:3、16:9、9:16"},
							"items": map[string]any{
								"type":        "array",
								"description": "要生成的画面列表（1~12 张）",
								"items": map[string]any{
									"type": "object",
									"properties": map[string]any{
										"theme":  map[string]any{"type": "string", "description": "具体生动的画面主体与场景描述"},
										"style":  map[string]any{"type": "string", "description": "画风编号，如 FA-002"},
										"style2": map[string]any{"type": "string", "description": "可选第二画风编号"},
										"layout": map[string]any{"type": "string", "description": "可选图型编号，如 SC-001"},
										"color":  map[string]any{"type": "string", "description": "可选主题色编号"},
										"ratio":  map[string]any{"type": "string", "description": "单张比例，可省略继承默认"},
										"text":   map[string]any{"type": "string", "description": "图文/海报模式下画面内必现文字；中文需求下默认全部使用简体中文文案，不要擅自添加英文主标题"},
										"mode":   map[string]any{"type": "string", "enum": []string{"graphic-text", "pure-image", "poster"}},
									},
									"required": []string{"theme"},
								},
							},
						},
						"required": []string{"items"},
					},
				},
			},
		)
	}
	return append(defs, []providers.ToolDef{
		{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        "list_skills",
				Description: "列出用户当前已安装的自定义 Skills。",
				Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
			},
		},
		{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        "install_skill",
				Description: "安装一个 Skill。可传入本地路径/目录/zip/HTTP或GitHub链接(source)，也可直接由 AI 编写 SKILL.md 内容(name/description/content)并安装。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"source":      map[string]any{"type": "string", "description": "本地目录、.md/.zip 文件路径，或 HTTP/HTTPS/GitHub 链接"},
						"id":          map[string]any{"type": "string", "description": "可选 Skill ID（英文字母数字短横线）"},
						"name":        map[string]any{"type": "string", "description": "直接创建时的 Skill 名称"},
						"description": map[string]any{"type": "string", "description": "直接创建时的简短说明"},
						"content":     map[string]any{"type": "string", "description": "直接创建时的 SKILL.md Markdown 指令正文"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        "update_skill",
				Description: "免重启在线动态更新内置官方手绘 Skill（默认 id 为 handraw-skill）或其他支持远端同步的 Skill。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id": map[string]any{"type": "string", "description": "要更新的 Skill ID，留空则默认更新内置官方手绘skill (handraw-skill)"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        "remove_skill",
				Description: "卸载指定 ID 的自定义 Skill。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id": map[string]any{"type": "string", "description": "要卸载的 Skill ID"},
					},
					"required": []string{"id"},
				},
			},
		},
		{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        "list_plugins",
				Description: "列出当前已安装的内置与社区插件及其启用状态。",
				Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
			},
		},
		{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        "search_market_plugins",
				Description: "搜索官方及已配置插件市场中的可用插件。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{"type": "string", "description": "搜索关键词，留空返回推荐列表"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        "install_plugin",
				Description: "从插件市场（传 marketName）或直接从地址/本地路径（传 source）安装插件并默认启用。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"marketName": map[string]any{"type": "string", "description": "插件市场中的插件名称（name）"},
						"sourceId":   map[string]any{"type": "string", "description": "可选市场源 ID"},
						"source":     map[string]any{"type": "string", "description": "直接安装时的 Git URL / zip URL / 本地路径"},
						"enable":     map[string]any{"type": "boolean", "description": "安装后是否立即启用，默认 true"},
					},
				},
			},
		},
	}...)
}

type chatExecContext struct {
	srv           *Server
	imageModelRef string
	resolution    string
	defaultRatio  string
	directPrompt  bool
	refs          []string
	confirmed     bool
	resp          *chatTurnResponse
	lastGenTitle  string
	lastGenItems  []map[string]any
}

func (c *chatExecContext) runTool(ctx context.Context, name, rawArgs string) (string, chatToolTrace) {
	label := chatToolLabels[name]
	if label == "" {
		label = name
	}
	fail := func(msg string) (string, chatToolTrace) {
		b, _ := json.Marshal(map[string]any{"ok": false, "error": msg})
		return string(b), chatToolTrace{Name: name, Label: label, Summary: msg, OK: false}
	}
	okOut := func(summary string, payload any) (string, chatToolTrace) {
		b, _ := json.Marshal(payload)
		return string(b), chatToolTrace{Name: name, Label: label, Summary: summary, OK: true}
	}

	switch name {
	case "search_resources":
		var args struct {
			Kind  string `json:"kind"`
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &args)
		if args.Limit <= 0 || args.Limit > 20 {
			args.Limit = 10
		}
		p, err := c.srv.pack()
		if err != nil {
			return fail(err.Error())
		}
		tokens := tokenizeSearchQuery(args.Query)
		type scoredHit struct {
			score int
			item  map[string]string
		}
		var scored []scoredHit
		var fallback []map[string]string
		scoreText := func(hay string) int {
			if len(tokens) == 0 {
				return 1
			}
			low := strings.ToLower(hay)
			sc := 0
			for _, tok := range tokens {
				if strings.Contains(low, tok) {
					sc++
				}
			}
			return sc
		}
		snap := c.srv.communityCatalog(ctx, false)
		switch strings.ToLower(args.Kind) {
		case "layouts":
			seen := map[string]bool{}
			for _, l := range snap.Layouts {
				k := strings.ToUpper(strings.TrimSpace(l.ID))
				if k == "" || seen[k] {
					continue
				}
				seen[k] = true
				m := map[string]string{"id": l.ID, "name": l.Name, "category": l.Category, "source": l.Source}
				if len(fallback) < args.Limit {
					fallback = append(fallback, m)
				}
				if sc := scoreText(l.ID + " " + l.Name + " " + l.Description + " " + l.Category); sc > 0 {
					scored = append(scored, scoredHit{score: sc, item: m})
				}
			}
			for _, l := range p.Layouts {
				if seen[strings.ToUpper(strings.TrimSpace(l.ID))] {
					continue
				}
				m := map[string]string{"id": l.ID, "name": l.Name, "category": l.Category}
				if len(fallback) < args.Limit {
					fallback = append(fallback, m)
				}
				if sc := scoreText(l.ID + " " + l.Name + " " + l.Category + " " + strings.Join(l.Keywords, " ")); sc > 0 {
					scored = append(scored, scoredHit{score: sc, item: m})
				}
			}
		case "colors":
			for _, col := range p.Colors {
				m := map[string]string{"id": col.ID, "name": col.NameZh, "category": col.CategoryZh}
				if len(fallback) < args.Limit {
					fallback = append(fallback, m)
				}
				if sc := scoreText(col.ID + " " + col.NameZh + " " + col.CategoryZh + " " + col.QuoteZh); sc > 0 {
					scored = append(scored, scoredHit{score: sc, item: m})
				}
			}
		case "tones":
			for _, tn := range p.Tones {
				m := map[string]string{"id": tn.ID, "name": tn.NameZh}
				if len(fallback) < args.Limit {
					fallback = append(fallback, m)
				}
				if sc := scoreText(tn.ID + " " + tn.NameZh + " " + tn.DescZh); sc > 0 {
					scored = append(scored, scoredHit{score: sc, item: m})
				}
			}
		default:
			seen := map[string]bool{}
			for _, st := range snap.Styles {
				k := strings.ToUpper(strings.TrimSpace(st.Number))
				if k == "" || seen[k] {
					continue
				}
				seen[k] = true
				m := map[string]string{
					"id":     st.Number,
					"name":   firstStr(st.NameZh, st.GenerationName),
					"source": st.Source,
				}
				if len(fallback) < args.Limit {
					fallback = append(fallback, m)
				}
				if sc := scoreText(st.Number + " " + st.NameZh + " " + st.GenerationName + " " + st.Description + " " + st.GroupZh); sc > 0 {
					scored = append(scored, scoredHit{score: sc, item: m})
				}
			}
			for _, st := range p.Styles {
				if seen[strings.ToUpper(strings.TrimSpace(st.Number))] {
					continue
				}
				m := map[string]string{
					"id":     st.Number,
					"name":   firstStr(st.NameZh, st.GenerationName),
					"traits": firstNRunes(st.Traits, 50),
				}
				if len(fallback) < args.Limit {
					fallback = append(fallback, m)
				}
				if sc := scoreText(st.Number + " " + st.NameZh + " " + st.GenerationName + " " + st.Traits + " " + st.GroupZh); sc > 0 {
					scored = append(scored, scoredHit{score: sc, item: m})
				}
			}
		}
		sort.SliceStable(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
		hits := make([]map[string]string, 0, args.Limit)
		for _, sh := range scored {
			hits = append(hits, sh.item)
			if len(hits) >= args.Limit {
				break
			}
		}
		note := ""
		if len(hits) == 0 && len(fallback) > 0 {
			hits = fallback
			note = "未精确命中关键词，已返回常用候选，可直接选用编号并调用 generate_images"
		}
		return okOut(fmt.Sprintf("找到 %d 条 %s 资源", len(hits), firstStr(args.Kind, "styles")), map[string]any{"ok": true, "items": hits, "note": note})

	case "generate_images":
		var args struct {
			Title string `json:"title"`
			Mode  string `json:"mode"`
			Ratio string `json:"ratio"`
			Items []struct {
				Prompt string `json:"prompt"`
				Theme  string `json:"theme"`
				Style  string `json:"style"`
				Style2 string `json:"style2"`
				Layout string `json:"layout"`
				Color  string `json:"color"`
				Ratio  string `json:"ratio"`
				Text   string `json:"text"`
				Mode   string `json:"mode"`
			} `json:"items"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || len(args.Items) == 0 {
			return fail("缺少生图 items 参数")
		}
		if len(args.Items) > 12 {
			args.Items = args.Items[:12]
		}
		baseRatio := normalizeChatRatio(args.Ratio, c.defaultRatio)
		genItems := make([]map[string]any, 0, len(args.Items))
		var payload map[string]any
		if c.directPrompt {
			for _, it := range args.Items {
				rawP := firstStr(strings.TrimSpace(it.Prompt), strings.TrimSpace(it.Theme))
				if rawP == "" {
					continue
				}
				genItems = append(genItems, map[string]any{
					"prompt": rawP,
					"theme":  firstStr(strings.TrimSpace(it.Theme), rawP),
					"ratio":  normalizeChatRatio(it.Ratio, baseRatio),
					"mode":   "pure-image",
				})
			}
			if len(genItems) == 0 {
				return fail("缺少要直出的提示词内容")
			}
			runMode := "single"
			if len(genItems) > 1 {
				runMode = "series"
			}
			firstText := firstStr(fmt.Sprint(genItems[0]["theme"]), fmt.Sprint(genItems[0]["prompt"]))
			payload = map[string]any{
				"mode":         runMode,
				"title":        firstStr(strings.TrimSpace(args.Title), firstNRunes(firstText, 24), "直出创作"),
				"modelRef":     c.imageModelRef,
				"resolution":   c.resolution,
				"quality":      "standard",
				"confirmed":    c.confirmed,
				"directPrompt": true,
				"refs":         c.refs,
				"items":        genItems,
				"recipe":       map[string]any{},
			}
		} else {
			p, _ := c.srv.pack()
			snap := c.srv.communityCatalog(ctx, false)
			defStyle := defaultFreePackStyle(p, snap).Number
			baseMode := normalizeChatMode(args.Mode)
			for _, it := range args.Items {
				m := baseMode
				if strings.TrimSpace(it.Mode) != "" {
					m = normalizeChatMode(it.Mode)
				}
				stID := strings.TrimSpace(it.Style)
				if stID != "" {
					if found, ok := resolveStyleFromSnapshot(p, snap, stID); ok {
						stID = found.Number
					} else {
						stID = defStyle
					}
				}
				if stID == "" {
					stID = defStyle
				}
				layID := strings.TrimSpace(it.Layout)
				isLogo := prompt.IsLogoLayoutID(layID)
				if p != nil && layID != "" {
					if found, ok := p.Layout(layID); ok {
						layID = found.ID
						isLogo = prompt.IsLogoLayout(found)
					} else {
						layID = ""
						isLogo = false
					}
				}
				if isLogo {
					m = "pure-image"
				} else if m == "pure-image" {
					layID = ""
				}
				genItems = append(genItems, map[string]any{
					"theme":  firstStr(strings.TrimSpace(it.Theme), strings.TrimSpace(it.Prompt)),
					"style":  stID,
					"style2": strings.TrimSpace(it.Style2),
					"layout": layID,
					"color":  strings.TrimSpace(it.Color),
					"ratio":  normalizeChatRatio(it.Ratio, baseRatio),
					"text":   strings.TrimSpace(it.Text),
					"mode":   m,
				})
			}
			runMode := "single"
			if len(genItems) > 1 {
				runMode = "series"
			}
			payload = map[string]any{
				"mode":       runMode,
				"title":      firstStr(strings.TrimSpace(args.Title), firstNRunes(args.Items[0].Theme, 24), "会话生图"),
				"modelRef":   c.imageModelRef,
				"resolution": c.resolution,
				"quality":    "standard",
				"confirmed":  c.confirmed,
				"refs":       c.refs,
				"items":      genItems,
				"recipe": map[string]any{
					"styleIds": []string{fmt.Sprint(genItems[0]["style"])},
					"ratio":    baseRatio,
					"mode":     baseMode,
				},
			}
		}
		res, err := c.srv.invokeLocalJSON(ctx, c.srv.generate, payload)
		if err != nil {
			return fail(err.Error())
		}
		m, _ := res.(map[string]any)
		if need, _ := m["needConfirm"].(bool); need {
			c.resp.PendingConfirm = m
			return okOut(fmt.Sprintf("预计生成 %v 张，需费用二次确认", m["count"]), m)
		}
		if runObj, ok := m["run"]; ok && runObj != nil {
			c.resp.Runs = append(c.resp.Runs, runObj)
		}
		c.lastGenTitle = fmt.Sprint(payload["title"])
		c.lastGenItems = append(c.lastGenItems, genItems...)
		return okOut(fmt.Sprintf("已提交 %d 张生图任务（模型 %s）", len(genItems), firstStr(c.imageModelRef, "默认")), map[string]any{
			"ok":    true,
			"count": len(genItems),
			"run":   m["run"],
		})

	case "list_skills":
		items, err := c.srv.skillsManager().List()
		if err != nil {
			return fail(err.Error())
		}
		brief := make([]map[string]any, 0, len(items))
		for _, sk := range items {
			brief = append(brief, map[string]any{
				"id":              sk.ID,
				"name":            sk.Name,
				"description":     sk.Description,
				"enabled":         sk.Enabled,
				"builtin":         sk.Builtin,
				"version":         sk.Version,
				"latestVersion":   sk.LatestVersion,
				"updateAvailable": sk.UpdateAvailable,
				"updatable":       sk.Updatable,
				"source":          sk.Source,
			})
		}
		return okOut(fmt.Sprintf("共 %d 个已安装 Skill", len(brief)), map[string]any{"ok": true, "items": brief})

	case "update_skill":
		var args struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &args)
		id := strings.TrimSpace(args.ID)
		if id == "" {
			id = skills.BuiltinHandrawSkillID
		}
		sk, changed, err := c.srv.skillsManager().Update(ctx, id)
		if err != nil {
			return fail(err.Error())
		}
		c.resp.SkillsChanged = true
		c.srv.Emit("skills", map[string]any{"updated": true, "changed": changed, "id": sk.ID, "version": sk.Version})
		msg := fmt.Sprintf("Skill「%s」已是最新版本 %s", sk.Name, sk.Version)
		if changed {
			msg = fmt.Sprintf("已热更新 Skill「%s」至 %s（免重启生效）", sk.Name, sk.Version)
		}
		return okOut(msg, map[string]any{
			"ok":      true,
			"updated": changed,
			"id":      sk.ID,
			"name":    sk.Name,
			"version": sk.Version,
		})

	case "install_skill":
		var args struct {
			Source      string `json:"source"`
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Content     string `json:"content"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return fail("install_skill 参数无效")
		}
		mgr := c.srv.skillsManager()
		var (
			sk  skills.Skill
			err error
		)
		if strings.TrimSpace(args.Source) != "" {
			sk, err = mgr.InstallFromSource(ctx, args.Source)
		} else {
			sk, err = mgr.InstallInline(args.ID, args.Name, args.Description, args.Content, "chat")
		}
		if err != nil {
			return fail(err.Error())
		}
		c.resp.SkillsChanged = true
		c.srv.Emit("skills", map[string]any{"updated": true, "id": sk.ID})
		return okOut(fmt.Sprintf("已安装 Skill「%s」(%s)", sk.Name, sk.ID), map[string]any{
			"ok":          true,
			"id":          sk.ID,
			"name":        sk.Name,
			"description": sk.Description,
			"enabled":     sk.Enabled,
		})

	case "remove_skill":
		var args struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &args)
		if err := c.srv.skillsManager().Remove(args.ID); err != nil {
			return fail(err.Error())
		}
		c.resp.SkillsChanged = true
		c.srv.Emit("skills", map[string]any{"updated": true, "removed": args.ID})
		return okOut("已卸载 Skill: "+args.ID, map[string]any{"ok": true, "removed": args.ID})

	case "list_plugins":
		out := map[string]any{
			"ok":        true,
			"builtin":   c.srv.Plugins.States(),
			"community": c.srv.Plugins.ListCommunity(c.srv.enabledPlugins()),
		}
		return okOut("已获取插件列表", out)

	case "search_market_plugins":
		var args struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &args)
		req, _ := http.NewRequestWithContext(ctx, "GET", "/api/plugins/market", nil)
		raw, err := c.srv.pluginMarketList(httptest.NewRecorder(), req)
		if err != nil {
			return fail(err.Error())
		}
		m, _ := raw.(map[string]any)
		allPlugs, _ := m["plugins"].([]marketViewPlugin)
		q := strings.ToLower(strings.TrimSpace(args.Query))
		var hits []map[string]any
		for _, pl := range allPlugs {
			if q != "" && !strings.Contains(strings.ToLower(pl.Name+" "+pl.Title+" "+pl.Description+" "+strings.Join(pl.Categories, " ")), q) {
				continue
			}
			hits = append(hits, map[string]any{
				"name":          pl.Name,
				"title":         pl.Title,
				"description":   pl.Description,
				"sourceId":      pl.SourceID,
				"latestVersion": pl.LatestVersion,
				"installed":     pl.Installed,
				"enabled":       pl.Enabled,
			})
			if len(hits) >= 12 {
				break
			}
		}
		return okOut(fmt.Sprintf("插件市场匹配到 %d 个插件", len(hits)), map[string]any{"ok": true, "plugins": hits, "errors": m["errors"]})

	case "install_plugin":
		var args struct {
			MarketName string `json:"marketName"`
			SourceID   string `json:"sourceId"`
			Source     string `json:"source"`
			Enable     *bool  `json:"enable"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return fail("install_plugin 参数无效")
		}
		enable := args.Enable == nil || *args.Enable
		if strings.TrimSpace(args.MarketName) != "" {
			res, err := c.srv.invokeLocalJSON(ctx, c.srv.pluginMarketInstall, map[string]any{
				"sourceId": strings.TrimSpace(args.SourceID),
				"name":     strings.TrimSpace(args.MarketName),
				"enable":   enable,
			})
			if err != nil {
				return fail(err.Error())
			}
			c.resp.PluginsChanged = true
			return okOut("已从插件市场安装插件："+args.MarketName, map[string]any{"ok": true, "result": res})
		}
		if strings.TrimSpace(args.Source) != "" {
			plug, err := c.srv.Plugins.Install(ctx, strings.TrimSpace(args.Source))
			if err != nil {
				return fail(err.Error())
			}
			if enable {
				_, _ = settings.Update(func(st *settings.Settings) error {
					if st.Plugins == nil {
						st.Plugins = map[string]bool{}
					}
					st.Plugins["community:"+plug.ID] = true
					return nil
				})
				plug.Enabled = true
				if plug.Kind == "dsh" && c.srv.DSH != nil {
					_ = c.srv.SyncDSH(ctx)
				}
			}
			c.srv.Emit("plugins", c.srv.Plugins.States())
			c.resp.PluginsChanged = true
			return okOut(fmt.Sprintf("已安装插件「%s」(%s)", firstStr(plug.Name, plug.ID), plug.ID), map[string]any{"ok": true, "plugin": plug})
		}
		return fail("请提供 marketName 或 source")

	default:
		return fail("未知工具：" + name)
	}
}

func (s *Server) handleChatSlashCommand(ctx context.Context, text string, resp *chatTurnResponse) (bool, error) {
	if text == "/update-skill" || strings.HasPrefix(text, "/update-skill ") {
		id := strings.TrimSpace(strings.TrimPrefix(text, "/update-skill"))
		if id == "" {
			id = skills.BuiltinHandrawSkillID
		}
		sk, changed, err := s.skillsManager().Update(ctx, id)
		if err != nil {
			return true, bad(err.Error())
		}
		resp.SkillsChanged = true
		s.Emit("skills", map[string]any{"updated": true, "changed": changed, "id": sk.ID, "version": sk.Version})
		summary := fmt.Sprintf("Skill「%s」已是最新（%s）", sk.Name, sk.Version)
		if changed {
			summary = fmt.Sprintf("已在线热更新 Skill「%s」至 %s", sk.Name, sk.Version)
		}
		resp.ToolCalls = append(resp.ToolCalls, chatToolTrace{
			Name: "update_skill", Label: chatToolLabels["update_skill"],
			Summary: summary, OK: true,
		})
		resp.Reply = summary + "，无需重启即可直接生效。"
		return true, nil
	}
	if strings.HasPrefix(text, "/install-skill ") {
		src := strings.TrimSpace(strings.TrimPrefix(text, "/install-skill "))
		sk, err := s.skillsManager().InstallFromSource(ctx, src)
		if err != nil {
			return true, bad(err.Error())
		}
		resp.SkillsChanged = true
		s.Emit("skills", map[string]any{"updated": true, "id": sk.ID})
		resp.ToolCalls = append(resp.ToolCalls, chatToolTrace{
			Name: "install_skill", Label: chatToolLabels["install_skill"],
			Summary: fmt.Sprintf("已安装 Skill「%s」(%s)", sk.Name, sk.ID), OK: true,
		})
		resp.Reply = fmt.Sprintf("已成功安装 Skill **%s** (`%s`)，并已默认启用。\n\n你可以在左侧 Skills 面板随时开关，或在输入框用 `/%s` 显式调用它。", sk.Name, sk.ID, sk.ID)
		return true, nil
	}
	if strings.HasPrefix(text, "/install-plugin ") {
		src := strings.TrimSpace(strings.TrimPrefix(text, "/install-plugin "))
		c := &chatExecContext{srv: s, resp: resp}
		argObj := map[string]any{"enable": true}
		if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") || strings.Contains(src, "\\") || strings.Contains(src, "/") {
			argObj["source"] = src
		} else {
			argObj["marketName"] = src
		}
		b, _ := json.Marshal(argObj)
		_, trace := c.runTool(ctx, "install_plugin", string(b))
		resp.ToolCalls = append(resp.ToolCalls, trace)
		if !trace.OK {
			return true, bad(trace.Summary)
		}
		resp.Reply = fmt.Sprintf("已完成插件安装：%s。侧边栏导航会自动刷新。", trace.Summary)
		return true, nil
	}
	return false, nil
}

var (
	reDrawIntent    = regexp.MustCompile(`(?i)(画一|画\s*\d+|画[两二三四五六七八九十]|帮我画|给我画|生图|生成.{0,8}(图|画|海报|插画|手账|封面)|来[一两二三四五六七八九十\d]+[张幅页]|九宫格|四格|海报|插画|手账|draw|generate\s+image)`)
	reInstallSkill  = regexp.MustCompile(`(?i)(安装|添加|导入).{0,6}(skill|技能)`)
	reUpdateSkill   = regexp.MustCompile(`(?i)(更新|升级|同步).{0,6}(手绘\s*)?(skill|技能)`)
	reInstallPlugin = regexp.MustCompile(`(?i)(安装|搜索|查看|逛).{0,6}(插件|plugin)`)
	reURLOrPath     = regexp.MustCompile(`(https?://\S+|[A-Za-z]:\\[^\s"'<>]+|/[^\s"'<>]+\.(?:md|zip))`)
)

func (s *Server) handleChatWithoutTextProvider(ctx context.Context, text string, execCtx *chatExecContext) (*chatTurnResponse, error) {
	// 0. Skill update intent (e.g. "更新手绘skill")
	if reUpdateSkill.MatchString(text) {
		b, _ := json.Marshal(map[string]any{"id": skills.BuiltinHandrawSkillID})
		_, trace := execCtx.runTool(ctx, "update_skill", string(b))
		execCtx.resp.ToolCalls = append(execCtx.resp.ToolCalls, trace)
		if trace.OK {
			execCtx.resp.Reply = trace.Summary + "。"
		} else {
			execCtx.resp.Reply = "更新手绘 Skill 失败：" + trace.Summary
		}
		return execCtx.resp, nil
	}
	// 1. Skill installation intent with path/URL
	if reInstallSkill.MatchString(text) {
		if m := reURLOrPath.FindString(text); m != "" {
			b, _ := json.Marshal(map[string]any{"source": strings.TrimRight(m, ".,;，。；）)")})
			_, trace := execCtx.runTool(ctx, "install_skill", string(b))
			execCtx.resp.ToolCalls = append(execCtx.resp.ToolCalls, trace)
			if trace.OK {
				execCtx.resp.Reply = fmt.Sprintf("已为你完成安装：%s。现在可以直接在会话中使用它。", trace.Summary)
			} else {
				execCtx.resp.Reply = "安装 Skill 未成功：" + trace.Summary
			}
			return execCtx.resp, nil
		}
		_, trace := execCtx.runTool(ctx, "list_skills", "{}")
		execCtx.resp.ToolCalls = append(execCtx.resp.ToolCalls, trace)
		execCtx.resp.Reply = "请附上 Skill 的本地目录、`.md`/`.zip` 路径或 GitHub 链接（例如：`/install-skill https://...`），或点击左侧「Skills → + 安装」直接创建。"
		return execCtx.resp, nil
	}

	// 2. Plugin search/install intent
	if reInstallPlugin.MatchString(text) {
		if strings.Contains(text, "安装") {
			if m := reURLOrPath.FindString(text); m != "" {
				b, _ := json.Marshal(map[string]any{"source": strings.TrimRight(m, ".,;，。；）)"), "enable": true})
				_, trace := execCtx.runTool(ctx, "install_plugin", string(b))
				execCtx.resp.ToolCalls = append(execCtx.resp.ToolCalls, trace)
				execCtx.resp.Reply = trace.Summary
				return execCtx.resp, nil
			}
		}
		out, trace := execCtx.runTool(ctx, "search_market_plugins", `{"query":""}`)
		execCtx.resp.ToolCalls = append(execCtx.resp.ToolCalls, trace)
		var parsed struct {
			Plugins []struct {
				Name        string `json:"name"`
				Title       string `json:"title"`
				Description string `json:"description"`
				Installed   bool   `json:"installed"`
			} `json:"plugins"`
		}
		_ = json.Unmarshal([]byte(out), &parsed)
		if len(parsed.Plugins) > 0 {
			var sb strings.Builder
			sb.WriteString("为你从插件市场查到以下插件（输入 `/install-plugin 插件名` 可直接安装）：\n\n")
			for i, pl := range parsed.Plugins {
				if i >= 8 {
					break
				}
				mark := ""
				if pl.Installed {
					mark = " *(已安装)*"
				}
				sb.WriteString(fmt.Sprintf("- **%s** (`%s`)%s：%s\n", firstStr(pl.Title, pl.Name), pl.Name, mark, pl.Description))
			}
			execCtx.resp.Reply = sb.String()
		} else {
			execCtx.resp.Reply = "当前未能拉取到插件市场列表，你可以直接发送 `/install-plugin <插件链接或本地路径>` 安装插件。"
		}
		return execCtx.resp, nil
	}

	// 3. Direct-prompt mode without text model: send user text verbatim to generate_images (#87)
	if execCtx.directPrompt && strings.TrimSpace(text) != "" {
		argBytes, _ := json.Marshal(map[string]any{
			"title": firstNRunes(text, 24),
			"ratio": execCtx.defaultRatio,
			"items": []map[string]any{
				{"prompt": text, "theme": text, "ratio": execCtx.defaultRatio},
			},
		})
		_, trace := execCtx.runTool(ctx, "generate_images", string(argBytes))
		execCtx.resp.ToolCalls = append(execCtx.resp.ToolCalls, trace)
		if !trace.OK {
			execCtx.resp.Reply = "提交直出生图任务失败：" + trace.Summary
		} else if execCtx.resp.PendingConfirm != nil {
			execCtx.resp.Reply = "本次生图预计费用超过了你设置的确认阈值，请点击下方「确认继续生成」。"
		} else {
			execCtx.resp.Reply = fmt.Sprintf("已按 **⚡ 提示词直出模式**（未调用手绘 Skill）使用模型 `%s` 提交生图任务，图像完成后会在下方自动显影。", firstStr(execCtx.imageModelRef, "默认模型"))
		}
		return execCtx.resp, nil
	}

	// 4. Chat-to-draw intent (single or multi!)
	if reDrawIntent.MatchString(text) {
		rawPlan, err := s.invokeLocalJSON(ctx, s.studioChatPlan, map[string]any{
			"message": text,
			"selected": map[string]any{
				"ratio": execCtx.defaultRatio,
			},
		})
		if err != nil {
			return nil, err
		}
		plan, _ := rawPlan.(*chatPlanResponse)
		if plan == nil {
			b, _ := json.Marshal(rawPlan)
			plan = &chatPlanResponse{}
			_ = json.Unmarshal(b, plan)
		}
		if len(plan.Items) > 0 {
			genItems := make([]map[string]any, 0, len(plan.Items))
			for _, it := range plan.Items {
				genItems = append(genItems, map[string]any{
					"theme":  it.Subject,
					"style":  plan.Common.Style1,
					"style2": plan.Common.Style2,
					"layout": it.Layout,
					"color":  firstStr(strings.Join(plan.Common.Colors, ","), ""),
					"ratio":  it.Ratio,
					"text":   it.DisplayCopy,
					"mode":   plan.Common.Mode,
				})
			}
			argBytes, _ := json.Marshal(map[string]any{
				"title": firstNRunes(text, 24),
				"mode":  plan.Common.Mode,
				"ratio": plan.Common.Ratio,
				"items": genItems,
			})
			_, trace := execCtx.runTool(ctx, "generate_images", string(argBytes))
			execCtx.resp.ToolCalls = append(execCtx.resp.ToolCalls, trace)
			if !trace.OK {
				execCtx.resp.Reply = "提交生图任务失败：" + trace.Summary
			} else if execCtx.resp.PendingConfirm != nil {
				execCtx.resp.Reply = "本次生图预计费用超过了你设置的确认阈值，请点击下方「确认继续生成」。"
			} else {
				execCtx.resp.Reply = fmt.Sprintf("%s\n\n已使用生图模型 `%s` 提交 **%d 张** 画面任务，生成完成后会自动显影在下方。", plan.Reply, firstStr(execCtx.imageModelRef, "默认模型"), len(genItems))
			}
			return execCtx.resp, nil
		}
	}

	// 4. General chat without configured text model
	execCtx.resp.Reply = strings.TrimSpace(`当前尚未配置可用于自由对话的第三方 OpenAI 兼容文本模型。

你可以：
1. 在 **设置 → 模型与接口** 添加一个文本模型（支持 DeepSeek、OpenAI、中转站等），并在底部 **文本** 下拉框选中它，或登录手绘风账号使用网站官方智能文字服务。
2. 即使暂未配置文本模型，你也可以直接在这里：
   - **对话生图**：例如发送「画 4 张周末咖啡店治愈手账」或「画一张雨夜书店插画」
   - **安装 Skill**：发送 ` + "`/install-skill <本地路径或链接>`" + `
   - **安装插件**：发送「搜索插件」或 ` + "`/install-plugin <插件名或链接>`")
	return execCtx.resp, nil
}

func tokenizeSearchQuery(q string) []string {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	parts := strings.FieldsFunc(q, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', ',', '，', '、', '/', '+', '|', ';', '；':
			return true
		}
		return false
	})
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
