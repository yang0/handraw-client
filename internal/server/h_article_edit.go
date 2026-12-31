package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/site"
)

type articleEditHistoryTurn struct {
	Role    string `json:"role"` // "user" | "assistant"
	Content string `json:"content"`
}

type articleEditRequest struct {
	Title           string                   `json:"title"`
	Content         string                   `json:"content"`
	ActiveFile      string                   `json:"activeFile,omitempty"`      // vault-relative path of active file for scoped AGENTS.md (#420)
	ContextPaths    []string                 `json:"contextPaths,omitempty"`    // @-referenced vault files/folders (#420)
	IgnoreRules     bool                     `json:"ignoreRules,omitempty"`     // temporarily mute AGENTS.md rules (#420)
	Instruction     string                   `json:"instruction"`
	Mode            string                   `json:"mode"`                      // "auto" | "edit" (default) | "advise" | "write"
	WriteGenre      string                   `json:"writeGenre,omitempty"`      // auto | wechat | xhs | essay | tutorial | story
	WriteLength     string                   `json:"writeLength,omitempty"`     // auto | short | medium | long
	OutlineOnly     bool                     `json:"outlineOnly,omitempty"`     // true -> plan outline first (returns mode="outline")
	UseCurrentAsRef bool                     `json:"useCurrentAsRef,omitempty"` // true -> attach current article as reference material in write mode
	Selection       string                   `json:"selection"`                 // optional selected passage for surgical local rewrite
	SelectionStart  int                      `json:"selectionStart"`            // optional UTF-16/rune start offset of selection in content
	SelectionEnd    int                      `json:"selectionEnd"`              // optional UTF-16/rune end offset of selection in content
	History         []articleEditHistoryTurn `json:"history"`                   // optional recent multi-turn context
	SkillIDs        []string                 `json:"skillIds"`
	TextModelRef    string                   `json:"textModelRef"`
	SessionKey      string                   `json:"sessionKey"`
	ToolMode        string                   `json:"toolMode,omitempty"`        // "read-only" | "workspace-write" (default) | "full-access" (#435)
	TraceID         string                   `json:"traceId,omitempty"`         // client-generated correlation id for live SSE step stream (#437)
	RequireApproval bool                     `json:"requireApproval,omitempty"` // prompt user before mutating tools (#440)
}

func attachChatMeta(out map[string]any, chatRes map[string]any) map[string]any {
	out["source"] = chatRes["source"]
	out["model"] = firstStr(asString(chatRes["model"]), asString(chatRes["service"]))
	if h := asString(chatRes["harness"]); h != "" {
		out["harness"] = h
	}
	if hn := asString(chatRes["harnessName"]); hn != "" {
		out["harnessName"] = hn
	}
	if ms, ok := chatRes["elapsedMs"]; ok {
		out["elapsedMs"] = ms
	}
	if ws, ok := chatRes["warmSession"].(bool); ok && ws {
		out["warmSession"] = true
	}
	return out
}

func appendArticleHistory(msgs []providers.ChatMessage, history []articleEditHistoryTurn) []providers.ChatMessage {
	if len(history) == 0 {
		return msgs
	}
	start := 0
	if len(history) > 8 {
		start = len(history) - 8
	}
	for _, h := range history[start:] {
		role := strings.ToLower(strings.TrimSpace(h.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		txt := strings.TrimSpace(h.Content)
		if txt == "" {
			continue
		}
		if r := []rune(txt); len(r) > 3200 {
			txt = string(r[:3200]) + "…"
		}
		msgs = append(msgs, providers.ChatMessage{Role: role, Content: txt})
	}
	return msgs
}

func isNonJSONModeValidationMessage(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	for _, tok := range []string{
		"messages_too_large",
		"too_many_messages",
		"too_many_images",
		"empty_messages",
		"invalid_messages",
		"invalid_role",
		"invalid_content_part_type",
		"tools_too_large",
		"too_many_tools",
		"invalid_image_url",
		"context_length_exceeded",
		"maximum context length",
		"单次对话文本总长度不能超过",
		"单次请求最多附带",
		"messages 不能为空",
	} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

func shouldRetryWithoutJSONMode(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var sne *site.NetworkError
	if errors.As(err, &sne) {
		return false
	}
	var he *harnesses.CLIError
	if errors.As(err, &he) {
		return false
	}
	if site.IsDeterministicAPIError(err) {
		return false
	}
	var se *site.APIError
	if errors.As(err, &se) {
		if isNonJSONModeValidationMessage(se.Message) {
			return false
		}
		// Only 400/422 can stem from response_format/json_object incompatibility;
		// auth/rate-limit/server timeouts must fail fast instead of doubling wait time (#514, #1003).
		return se.Status == http.StatusBadRequest || se.Status == http.StatusUnprocessableEntity
	}
	var pe *providers.APIError
	if errors.As(err, &pe) {
		if isNonJSONModeValidationMessage(pe.Text) {
			return false
		}
		return pe.Status == http.StatusBadRequest || pe.Status == http.StatusUnprocessableEntity
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "timeout") ||
		strings.Contains(low, "timed out") ||
		strings.Contains(low, "deadline exceeded") ||
		strings.Contains(low, "context canceled") ||
		strings.Contains(low, "请求文字模型失败") ||
		isNonJSONModeValidationMessage(low) {
		return false
	}
	return true
}

func (s *Server) executeHostChatWithJSONFallback(ctx context.Context, req hostChatRequest) (map[string]any, error) {
	res, err := s.executeHostChat(ctx, req)
	if err != nil && req.JSONMode && ctx.Err() == nil && shouldRetryWithoutJSONMode(err) {
		retry := req
		retry.JSONMode = false
		if retryRes, retryErr := s.executeHostChat(ctx, retry); retryErr == nil {
			res, err = retryRes, nil
		}
	}
	if err != nil || !req.JSONMode || ctx.Err() != nil {
		return res, err
	}
	if tcs, ok := res["toolCalls"].([]providers.ToolCall); ok && len(tcs) > 0 {
		return res, nil
	}

	// Universal JSON truncation recovery (#401): if a structured JSON response hit max_tokens
	// (finish_reason=length) or stopped mid-object, seamlessly continue up to 2 turns with
	// JSONMode=false so the fragment starts mid-JSON and stitches cleanly into valid JSON.
	accText := strings.TrimSpace(asString(res["text"]))
	fr := asString(res["finishReason"])
	for hop := 0; hop < 2 && isTruncatedJSONText(accText, fr) && ctx.Err() == nil; hop++ {
		contMsgs := make([]providers.ChatMessage, 0, len(req.Messages)+2)
		contMsgs = append(contMsgs, req.Messages...)
		contMsgs = append(contMsgs,
			providers.ChatMessage{Role: "assistant", Content: accText},
			providers.ChatMessage{
				Role:    "user",
				Content: "你的 JSON 输出在上一轮因长度被截断。请从上面最后一个字符紧接着无缝续写剩余 JSON，严禁重复已输出的内容，不要加 Markdown 代码块或任何解释，直到补全最外层闭合括号为止。",
			},
		)
		contReq := req
		contReq.Messages = contMsgs
		contReq.JSONMode = false // Mid-JSON continuation does not start with '{'
		if contReq.MaxTokens <= 0 {
			contReq.MaxTokens = 8192
		}
		contRes, contErr := s.executeHostChat(ctx, contReq)
		if contErr != nil {
			break
		}
		chunk := asString(contRes["text"])
		if strings.TrimSpace(chunk) == "" {
			break
		}
		stitched := stitchContinuedJSON(accText, chunk)
		if stitched == accText {
			break
		}
		accText = stitched
		fr = asString(contRes["finishReason"])
		res["text"] = accText
		res["content"] = accText
		res["finishReason"] = fr
		res["continuedTurns"] = hop + 1
		if _, complete := extractBalancedJSON(accText); complete {
			break
		}
	}
	return res, nil
}

const humanWritingBaseline = `【真人直出写作铁律（默认零 AI 味，除非 AGENTS.md 或 Skill 另有指定）】
1. 禁词清单：严禁使用「随着……的发展」「在当今……时代」「值得注意的是」「总而言之」「综上所述」「显而易见」「归根结底」「毫不夸张地说」「不得不承认」「不仅……而且……」「一方面……另一方面……」「赋能」「抓手」「闭环」「生态」「底层逻辑」「核心痛点」「降维打击」等 AI 套话与黑话。
2. 反 PPT 列表体：不要通篇用「1. **加粗短语**：一句话解释」来水字数！优先写自然连贯的段落，句子长短交错（短句断喝 + 细节长句），只在真有步骤或并列参数时用简洁列表。
3. 开头与结尾：第一段直接丢出具体场景、踩坑瞬间、反常识细节或真实动作，砍掉所有宏观铺垫；结尾自然停在余味、实操提示或取舍判断上，严禁「让我们一起拥抱……」「开启高效新篇章」式鸡汤升华。
4. 说人话与克制感：允许写出真实限制、取舍代价和「我为什么这么选」，用具体数字、操作按键、生活比喻替代空洞形容词；若 AGENTS.md 或已启用的 Skill 提供了作者个人口吻，以作者真实口吻为最高优先。`

func (s *Server) articleEdit(w http.ResponseWriter, r *http.Request) (any, error) {
	var req articleEditRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	instruction := strings.TrimSpace(req.Instruction)
	if instruction == "" {
		return nil, bad("请输入希望 AI 处理文章的具体要求")
	}
	content := strings.ReplaceAll(req.Content, "\r\n", "\n")
	title := strings.TrimSpace(req.Title)
	selection := strings.ReplaceAll(strings.TrimSpace(req.Selection), "\r\n", "\n")
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "auto", "advise", "write", "edit":
	default:
		mode = "edit"
	}
	// Smart routing (#419, #420):
	// - OutlineOnly always enters outline planning under "write".
	// - Empty / heading-only doc in "edit" or "auto" (without selection) seamlessly drafts 0->1.
	if req.OutlineOnly && selection == "" && mode != "advise" {
		mode = "write"
	} else if (mode == "edit" || mode == "auto") && selection == "" && isBlankArticleContent(content) {
		mode = "write"
	}

	// Discover active vault workspace rules (AGENTS.md / AGENTS.override.md / CLAUDE.md),
	// project-local skills (.agents/skills/*), and @-referenced vault context (#420).
	vaultDir, _ := s.activeArticleVaultDir()
	ws := discoverArticleWorkspaceRules(vaultDir, req.ActiveFile)
	loadedRules := ws.Rules
	if req.IgnoreRules {
		loadedRules = nil
	}
	rulesBlock := buildWorkspaceRulesPromptBlock(loadedRules)
	contextRefs := resolveArticleContextRefs(vaultDir, req.ContextPaths)

	globalSkills, _ := s.skillsManager().List()
	allSkills := mergeGlobalAndLocalSkills(globalSkills, ws.LocalSkills)
	activeSkills, _, cleanedInstruction := resolveActiveSkills(allSkills, req.SkillIDs, instruction)
	if strings.TrimSpace(cleanedInstruction) == "" {
		if mode == "advise" {
			if selection != "" {
				cleanedInstruction = "请结合语境解释或分析这段选中内容。"
			} else {
				cleanedInstruction = "请按照已启用的 Skill 规范，对这篇文章给出结构化诊断与具体改进建议。"
			}
		} else if mode == "write" {
			if req.OutlineOnly {
				cleanedInstruction = "请按照已启用的 Skill 规范，结合当前主题或素材规划一份清晰的中文文章结构大纲。"
			} else {
				cleanedInstruction = "请按照已启用的 Skill 规范，结合当前主题或素材撰写一篇完整的中文 Markdown 文章。"
			}
		} else if selection != "" {
			cleanedInstruction = "请按照已启用的 Skill 规范优化并润色选中的片段。"
		} else {
			cleanedInstruction = "请按照已启用的 Skill 规范优化并润色这篇 Markdown 文章。"
		}
	}

	localSkillByID := map[string]vaultLocalSkill{}
	for _, ls := range ws.LocalSkills {
		localSkillByID[ls.ID] = ls
	}
	usedSkills := make([]map[string]string, 0, len(activeSkills))
	activeGlobalIDs := make([]string, 0, len(activeSkills))
	var localSkillBuf strings.Builder
	for _, sk := range activeSkills {
		usedSkills = append(usedSkills, map[string]string{"id": sk.ID, "name": sk.Name})
		if ls, isLocal := localSkillByID[sk.ID]; isLocal {
			localSkillBuf.WriteString("\n\n<skill id=\"" + ls.ID + "\" name=\"" + ls.Name + "\" scope=\"workspace\">\n")
			localSkillBuf.WriteString(ls.Body)
			localSkillBuf.WriteString("\n</skill>")
		} else {
			activeGlobalIDs = append(activeGlobalIDs, sk.ID)
		}
	}
	localSkillSuffix := localSkillBuf.String()
	activeIDs := activeGlobalIDs

	toolMode := harnesses.NormalizeToolMode(req.ToolMode)
	if toolMode == "" {
		toolMode = "workspace-write"
	}

	tracker := &harnessResearchTracker{
		VaultDir:        vaultDir,
		ActiveFile:      strings.TrimSpace(req.ActiveFile),
		ToolMode:        toolMode,
		TraceID:         strings.TrimSpace(req.TraceID),
		SessionKey:      strings.TrimSpace(req.SessionKey),
		RequireApproval: req.RequireApproval,
		PreFetchedURLs:  map[string]bool{},
	}
	preFetchedBlock := ""
	if selection == "" {
		preFetchedBlock = s.preFetchInstructionURLs(r.Context(), cleanedInstruction, tracker)
	}
	if hmBlock := s.preFetchInstructionHmarkProjects(r.Context(), cleanedInstruction, tracker); hmBlock != "" {
		preFetchedBlock += hmBlock
	}

	toolsGuide := buildArticleHarnessToolsGuide(toolMode, vaultDir) + s.buildEnabledMCPToolsPromptBlock(r.Context())

	decorateSys := func(base string, withTools bool) string {
		out := strings.TrimSpace(base)
		if rulesBlock != "" {
			out += "\n\n" + rulesBlock
		}
		if localSkillSuffix != "" {
			out += "\n\n请同时遵循以下当前文章库内置的 Skill 规范：" + localSkillSuffix
		}
		if withTools {
			out += "\n\n" + toolsGuide
		}
		return out
	}

	attachWorkspaceMeta := func(m map[string]any) map[string]any {
		if len(loadedRules) > 0 {
			m["loadedRules"] = loadedRules
		}
		if len(contextRefs) > 0 {
			usedCtx := make([]map[string]any, 0, len(contextRefs))
			for _, ref := range contextRefs {
				usedCtx = append(usedCtx, map[string]any{"path": ref.Path, "kind": ref.Kind, "chars": ref.Chars})
			}
			m["usedContext"] = usedCtx
		}
		if len(tracker.Steps) > 0 {
			m["researchSteps"] = tracker.Steps
		}
		if len(tracker.DownloadedFiles) > 0 {
			m["downloadedFiles"] = tracker.DownloadedFiles
		}
		if tracker.VaultModified {
			m["vaultModified"] = true
		}
		if tracker.Usage.TotalTokens > 0 {
			m["usage"] = tracker.Usage
		}
		m["toolMode"] = toolMode
		return m
	}

	// 0. 0->1 New Article Writing & Outline Planning mode (#419, #420):
	// Supports both outline-first brainstorming (mode="outline") and full Markdown drafting (mode="write"),
	// with optional genre/length guidance, multi-turn iteration, active Skills, AGENTS.md rules, and @ context refs.
	if mode == "write" {
		genreDesc := describeWriteGenre(req.WriteGenre)
		lengthDesc := describeWriteLength(req.WriteLength)
		writeSessionKey := strings.TrimSpace(req.SessionKey)
		if writeSessionKey != "" {
			writeSessionKey += ":write"
		}
		var userMsg strings.Builder
		userMsg.WriteString("【创作需求】\n")
		userMsg.WriteString(cleanedInstruction)
		if genreDesc != "" || lengthDesc != "" {
			userMsg.WriteString("\n\n【写作规格】")
			if genreDesc != "" {
				userMsg.WriteString("\n- 体裁定位：")
				userMsg.WriteString(genreDesc)
			}
			if lengthDesc != "" {
				userMsg.WriteString("\n- 目标篇幅：")
				userMsg.WriteString(lengthDesc)
			}
		}
		if len(ws.Dirs) > 0 {
			userMsg.WriteString("\n\n【当前文章库目录（供建议保存路径参考）】\n")
			userMsg.WriteString(strings.Join(ws.Dirs, "、"))
		}
		if title != "" && isBlankArticleContent(content) {
			userMsg.WriteString("\n\n【草稿预拟标题（可沿用或优化）】\n")
			userMsg.WriteString(title)
		}
		if req.UseCurrentAsRef && !isBlankArticleContent(content) {
			refText := strings.TrimSpace(content)
			if r := []rune(refText); len(r) > 10000 {
				refText = string(r[:10000]) + "\n…（参考原文已截断）"
			}
			userMsg.WriteString("\n\n【参考素材（来自当前打开的文章，仅作为背景资料/衍生依据，请独立创作新文章，不要简单照抄）】")
			if title != "" {
				userMsg.WriteString("\n参考标题：")
				userMsg.WriteString(title)
			}
			userMsg.WriteString("\n")
			userMsg.WriteString(refText)
		}
		appendContextRefsToUserMsg(&userMsg, contextRefs)
		if preFetchedBlock != "" {
			userMsg.WriteString("\n\n【已自动预抓取指令中的外部链接（含公众号/X/网页正文与图片清单）】")
			userMsg.WriteString(preFetchedBlock)
		}

		msgs := appendArticleHistory(nil, req.History)
		msgs = append(msgs, providers.ChatMessage{Role: "user", Content: userMsg.String()})

		if req.OutlineOnly {
			sysPrompt := decorateSys(`你是资深中文内容策划与主编，擅长从 0 到 1 帮创作者梳理选题角度与清晰的文章大纲。

规则：
1. 紧扣用户的【创作需求】（以及项目目录 AGENTS.md 规则、已启用的 Skill 规范、写作规格、@参考素材与历史讨论），快速给出可直接落笔的结构化大纲。
2. 输出清晰易读的 Markdown（不要包裹 JSON），建议包含：
   - ### 备选标题（2~3 个不同切入角度，自然不标题党）
   - ### 核心观点与读者定位（1~2 句话说清写给谁、核心立意是什么）
   - ### 文章大纲（用 ## 标出每个主要章节，下面用简洁要点写清核心论据、场景细节或案例方向）
3. 如果对话历史中已经有大纲且用户提出了调整意见，请直接输出修订后的完整新版大纲，并在末尾用 1 句话说明调整点。
4. 保持干练克制，避免冗长客套话。`, true)

			chatRes, err := s.executeHostChatWithResearchLoop(r.Context(), hostChatRequest{
				ModelRef:   strings.TrimSpace(req.TextModelRef),
				Scene:      "articleEdit",
				Capability: "text",
				System:     sysPrompt,
				SkillIDs:   activeIDs,
				Messages:   msgs,
				JSONMode:   false,
				MaxTokens:  4096,
				SessionKey: writeSessionKey,
				WorkDir:    vaultDir,
				ToolMode:   toolMode,
			}, tracker)
			if err != nil {
				return nil, err
			}
			reply := strings.TrimSpace(asString(chatRes["text"]))
			if reply == "" {
				return nil, bad("AI 返回的大纲为空，请重试或换个文本模型")
			}
			return attachChatMeta(attachWorkspaceMeta(map[string]any{
				"ok":             true,
				"mode":           "outline",
				"reply":          reply,
				"suggestedTitle": extractSuggestedTitleFromOutline(reply, title),
				"usedSkills":     usedSkills,
			}), chatRes), nil
		}

		sysPrompt := decorateSys(`你是优秀的中文原创作者与内容编辑，擅长从 0 到 1 撰写结构清晰、有真细节、像真人自然表达的完整 Markdown 文章。

请根据【创作需求】（以及项目目录 AGENTS.md 规则、已启用的 Skill 规范、写作规格、@参考素材与历史讨论中的大纲或初稿反馈）完成创作，并严格只输出一个 JSON 对象，不要包含额外解释：

A. 如果用户只是打招呼、闲聊或纯提问（并未要求成稿或改稿），请返回：
{
  "noEdit": true,
  "reply": "简短自然的中文回复"
}

B. 正常成稿或基于历史大纲/初稿继续迭代时，请返回完整新稿：
{
  "title": "精准有吸引力的文章主标题（不要带 # 号或多余书名号）",
  "suggestedPath": "可选：贴合文章库已有目录与 AGENTS.md 归档约定的相对路径（如 公众号/文章标题.md，无合适子目录时直接写 文章标题.md）",
  "content": "完整可直接发布的 Markdown 正文（首行用 # 主标题，合理使用 ## 小标题、自然段落、具体细节与必要列表；严禁出现“好的，以下为您撰写…”等元话术）",
  "summary": "1~2 句话概括这篇新稿的切入角度与结构亮点（若是迭代修改则说明本轮调整点）"
}

写作要求：
- 需要外部资料、公众号/X 文章详情或真实配图时，先调用 web_search / fetch_url / download_file 或已启用的 MCP/本地工具；严禁虚构不存在的图片路径或 URL！凡是通过 download_file、MCP（如手绘图注导出截图）或本地工具实际保存到文章库内的真实图片，以及参考素材中真实存在的路径，都应直接写成 ![描述](相对路径) 嵌入正文；仅对尚未准备的配图位置写成「> 📷 建议配图：…」。
- 如果对话历史中已有确认过的大纲，请忠实按大纲结构展开并充实细节与案例。
- 如果对话历史中已有上一版新稿且用户提出局部/风格调整，请保留其余满意部分并针对性迭代完整新稿。
- 输出 JSON 前在心里默检一遍：砍掉开头宏观废话、删光禁词与机械加粗列表，确保读起来像真人随手写给朋友/读者的长文。

` + humanWritingBaseline, true)

		chatRes, err := s.executeHostChatWithResearchLoop(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.TextModelRef),
			Scene:      "articleEdit",
			Capability: "text",
			System:     sysPrompt,
			SkillIDs:   activeIDs,
			Messages:   msgs,
			JSONMode:   true,
			MaxTokens:  8192,
			SessionKey: writeSessionKey,
			WorkDir:    vaultDir,
			ToolMode:   toolMode,
		}, tracker)
		if err != nil {
			return nil, err
		}

		rawReply, _ := chatRes["text"].(string)
		fallbackTitle := ""
		if isBlankArticleContent(content) {
			fallbackTitle = title
		}
		parsed := parseArticleEditSmartOutput(rawReply, fallbackTitle, "")
		if parsed.noEdit && strings.TrimSpace(parsed.reply) != "" {
			return attachChatMeta(attachWorkspaceMeta(map[string]any{
				"ok":         true,
				"mode":       "advise",
				"reply":      strings.TrimSpace(parsed.reply),
				"usedSkills": usedSkills,
			}), chatRes), nil
		}
		if strings.TrimSpace(parsed.content) == "" {
			return nil, bad("AI 返回的新稿内容为空，请重试或换个文本模型")
		}
		cleanTitle := strings.TrimSpace(strings.TrimLeft(parsed.title, "# \t"))
		suggestedPath := sanitizeSuggestedArticlePath(parsed.suggestedPath, firstStr(cleanTitle, "未命名新文章"))
		extraFiles := collectTrackerSavedFiles(tracker)
		sanitizedContent, resolvedImages := sanitizeHallucinatedImagesWithMeta(
			parsed.content, vaultDir, req.ActiveFile, suggestedPath, content, cleanedInstruction, contextRefs, extraFiles,
		)
		if cleanTitle == "" {
			cleanTitle = extractMarkdownTitle(sanitizedContent, "未命名新文章.md")
			if suggestedPath == "" {
				suggestedPath = sanitizeSuggestedArticlePath(parsed.suggestedPath, cleanTitle)
			}
		}
		sum := strings.TrimSpace(parsed.summary)
		if sum == "" || sum == "已完成文章修改" {
			sum = "已完成新文章初稿"
		}
		resp := map[string]any{
			"ok":         true,
			"mode":       "write",
			"title":      cleanTitle,
			"content":    sanitizedContent,
			"summary":    sum,
			"usedSkills": usedSkills,
		}
		if suggestedPath != "" {
			resp["suggestedPath"] = suggestedPath
		}
		if len(resolvedImages) > 0 {
			resp["resolvedImages"] = resolvedImages
		}
		return attachChatMeta(attachWorkspaceMeta(resp), chatRes), nil
	}

	// 1. Ask AI / Q&A & Consultation mode (#148):
	// Answer general/conceptual questions directly instead of forcing full-article diagnosis,
	// and when a passage is selected, strictly scope context to that passage + narrow local window.
	if mode == "advise" {
		var sysPrompt string
		var userMsg strings.Builder
		var msgs []providers.ChatMessage
		sessionKey := strings.TrimSpace(req.SessionKey)

		if selection != "" {
			sysPrompt = strings.TrimSpace(`你是文章工作台的智能问答与写作助手。用户选中了文章中的一小段文字并向你提问。

规则（必须严格遵守）：
1. 优先直接、准确地回答用户的具体问题！
   - 如果用户问的是概念解释、术语含义、背景知识、对比或事实问题（例如「啥是矢量图」「SVG 和 PNG 区别」「这里提到的 XX 是什么意思」），直接用通俗清晰的语言解释清楚即可；可简短结合选中片段语境，绝对不要擅自跑去诊断整篇文章、点评全文结构或起标题！
   - 如果用户要求分析、挑刺、延伸或提建议，只围绕【选中片段】本身展开，不要偏题评论文章其他未选中的段落。
2. 【附近上下文】仅用于帮助你理解选区语境，不要把它当成诊断对象。
3. 直接输出清晰易读的 Markdown 正文，不要包裹 JSON。`)

			beforeCtx, afterCtx := extractSelectionContextWindow(content, selection, req.SelectionStart, req.SelectionEnd, 220)
			userMsg.WriteString("【用户问题】\n")
			userMsg.WriteString(cleanedInstruction)
			if title != "" {
				userMsg.WriteString("\n\n【文章标题（仅参考背景）】\n")
				userMsg.WriteString(title)
			}
			userMsg.WriteString("\n\n【选中片段】\n")
			userMsg.WriteString(selection)
			if beforeCtx != "" || afterCtx != "" {
				userMsg.WriteString("\n\n【附近上下文（仅帮助理解语境，不要诊断其他段落）】")
				if beforeCtx != "" {
					userMsg.WriteString("\n前文：")
					userMsg.WriteString(beforeCtx)
				}
				if afterCtx != "" {
					userMsg.WriteString("\n后文：")
					userMsg.WriteString(afterCtx)
				}
			}
			appendContextRefsToUserMsg(&userMsg, contextRefs)
			// Isolate selection Q&A from prior full-article history & warm full-article harness sessions (#148).
			msgs = []providers.ChatMessage{{Role: "user", Content: userMsg.String()}}
			sessionKey = ""
		} else {
			sysPrompt = strings.TrimSpace(`你是文章工作台的智能问答与写作助手。

规则（必须严格遵守）：
1. 先判断用户问题的真实意图，再决定回答方式：
   - 通用知识问答 / 概念解释 / 事实查证 / 举例启发（例如「啥是矢量图」「SVG 和 PNG 有什么区别」「帮我举个例子」）：请直接、通俗、准确地回答问题本身，绝对不要自作主张输出整篇文章诊断报告、改稿意见或起标题！
   - 文章诊断 / 起标题 / 结构点评 / 写作建议（当用户明确要求诊断文章、指出问题、起标题或给改稿建议时）：再紧扣文章原文，指出具体位置与问题原因，给出可执行的建议或编号方案。
2. 最终回答请直接输出清晰易读的 Markdown 正文（不要包裹 JSON）；但如果回答前需要先调用下方已授权的本地/外部工具（如 run_command、read_file、write_file、web_search 等），请先只输出对应的工具调用 JSON，系统会在本机真实执行并把结果交还给你，切勿声称“无法在用户机器上运行命令或读写文件”。`)

			userMsg.WriteString("【用户问题】\n")
			userMsg.WriteString(cleanedInstruction)
			if title != "" {
				userMsg.WriteString("\n\n【当前文章标题（按需参考）】\n")
				userMsg.WriteString(title)
			}
			if strings.TrimSpace(content) != "" {
				userMsg.WriteString("\n\n【当前文章正文（仅当问题涉及本文或用户明确要求诊断/起标题时参考；若用户只是问通用知识或概念问题，请直接回答问题本身，不要擅自诊断文章）】\n")
				userMsg.WriteString(content)
			}
			appendContextRefsToUserMsg(&userMsg, contextRefs)
			if preFetchedBlock != "" {
				userMsg.WriteString("\n\n【已自动预抓取指令中的外部链接（含公众号/X/网页正文与图片清单）】")
				userMsg.WriteString(preFetchedBlock)
			}
			msgs = appendArticleHistory(nil, req.History)
			msgs = append(msgs, providers.ChatMessage{Role: "user", Content: userMsg.String()})
		}

		chatRes, err := s.executeHostChatWithResearchLoop(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.TextModelRef),
			Scene:      "articleEdit",
			Capability: "text",
			System:     decorateSys(sysPrompt, true),
			SkillIDs:   activeIDs,
			Messages:   msgs,
			JSONMode:   false,
			MaxTokens:  8192,
			SessionKey: sessionKey,
			WorkDir:    vaultDir,
			ToolMode:   toolMode,
		}, tracker)
		if err != nil {
			return nil, err
		}
		reply := strings.TrimSpace(asString(chatRes["text"]))
		if reply == "" {
			return nil, bad("AI 返回的回复为空，请重试或换个文本模型")
		}
		return attachChatMeta(attachWorkspaceMeta(map[string]any{
			"ok":         true,
			"mode":       "advise",
			"reply":      reply,
			"selection":  selection,
			"usedSkills": usedSkills,
		}), chatRes), nil
	}

	// 2. Surgical selection rewrite mode: modify ONLY the highlighted passage (#145).
	// Never dump the entire article or reuse warm full-article harness sessions/history,
	// otherwise models & writing skills frequently return the rewritten full article.
	if selection != "" {
		sysPrompt := strings.TrimSpace(`你是精准的中文文章局部润色编辑。用户只选中了文章中的一小段文字要求局部改写。

铁律（必须严格遵守，优先级高于一切 Skill 与惯例）：
1. 只改写【选中待改片段】本身，绝对禁止输出文章标题、前文、后文、其他段落或整篇文章！
2. 即使已启用的写作 Skill 提到「输出完整正文」或「全文润色」，本次任务也仅将该 Skill 的文风/规则作用于【选中待改片段】，replacement 字段必须只包含改写后的这一小段文字。
3. 保持与前后文语气、人称、事实一致，保留片段内原有的 Markdown 格式或配图链接（如有）。
4. 严格只输出一个 JSON 对象，不要包含额外解释，字段如下：
{
  "replacement": "仅包含改写后的局部片段文本（严禁夹带前文、后文或全文）",
  "summary": "1 句话简洁概括本次局部修改点"
}`)
		beforeCtx, afterCtx := extractSelectionContextWindow(content, selection, req.SelectionStart, req.SelectionEnd, 220)
		var userMsg strings.Builder
		userMsg.WriteString("【修改要求】\n")
		userMsg.WriteString(cleanedInstruction)
		if title != "" {
			userMsg.WriteString("\n\n【文章标题（仅参考语境，禁止输出）】\n")
			userMsg.WriteString(title)
		}
		if beforeCtx != "" {
			userMsg.WriteString("\n\n【前文摘录（仅用于衔接，严禁输出到 replacement）】\n")
			userMsg.WriteString(beforeCtx)
		}
		userMsg.WriteString("\n\n【选中待改片段】\n（只改写并输出这一段，严禁带入标题或前后文）\n")
		userMsg.WriteString(selection)
		if afterCtx != "" {
			userMsg.WriteString("\n\n【后文摘录（仅用于衔接，严禁输出到 replacement）】\n")
			userMsg.WriteString(afterCtx)
		}

		// Intentionally do NOT attach full-article History or warm SessionKey so the model
		// cannot drift back into full-article rewrite mode.
		appendContextRefsToUserMsg(&userMsg, contextRefs)
		msgs := []providers.ChatMessage{{Role: "user", Content: userMsg.String()}}

		chatRes, err := s.executeHostChatWithResearchLoop(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.TextModelRef),
			Scene:      "articleEdit",
			Capability: "text",
			System:     decorateSys(sysPrompt, true),
			SkillIDs:   activeIDs,
			Messages:   msgs,
			JSONMode:   true,
			SessionKey: "",
			WorkDir:    vaultDir,
			ToolMode:   toolMode,
		}, tracker)
		if err != nil {
			return nil, err
		}
		rawReply, _ := chatRes["text"].(string)
		replacement, summary := parseArticleSelectionOutput(rawReply, selection, beforeCtx, afterCtx)
		if strings.TrimSpace(replacement) == "" {
			return nil, bad("AI 返回的局部改写结果为空，请重试或换个文本模型")
		}
		return attachChatMeta(attachWorkspaceMeta(map[string]any{
			"ok":          true,
			"mode":        "selection",
			"selection":   selection,
			"replacement": replacement,
			"summary":     summary,
			"usedSkills":  usedSkills,
		}), chatRes), nil
	}

	// 3. Smart Harness / Article Edit mode (#420):
	// - Pure greeting/question/diagnosis -> {"noEdit": true, "reply": "..."}
	// - Targeted edits -> fast incremental {"patches": [{"find": "...", "replace": "..."}]}
	// - Major rewrite -> {"title": "...", "content": "...", "summary": "..."}
	// - In mode="auto": user asking to create a brand-new article -> {"action": "create", "suggestedPath": "...", "title": "...", "content": "...", "summary": "..."}
	baseSysPrompt := `你是专业中文文章编辑与写作 Harness 助手。请根据【用户要求】（以及项目目录 AGENTS.md 规则、启用的 Skill 规范与 @参考上下文）处理任务，并严格只输出一个 JSON 对象，不要包含额外解释。

根据用户意图选择最轻量的返回格式：
A. 如果用户只是打招呼（如「你好」）、提问咨询、查概念、要标题灵感或只要求诊断不改稿，请直接返回：
{
  "noEdit": true,
  "reply": "清晰自然的中文 Markdown 回复"
}

B. 如果只需局部修改当前文章中的若干句子或段落（推荐，速度最快），请使用增量替换补丁（find 必须是原文中精确存在的连续片段）：
{
  "title": "修改后的主标题（不变可省略）",
  "patches": [
    { "find": "原文精确片段", "replace": "修改后的片段" }
  ],
  "summary": "1~2 句话概括修改点"
}

C. 如果需要对当前文章全文结构大幅重写或通篇润色，请返回完整正文：
{
  "title": "修改后的主标题（如无需修改则保持原标题）",
  "content": "修改后的完整 Markdown 正文",
  "summary": "1~2 句话简洁概括本次做了哪些修改"
}`
	if mode == "auto" {
		baseSysPrompt += `

D. 如果用户明确要求另写一篇**全新文章**（例如「帮我写一篇关于……的新文章」「参考 @某笔记 写一篇新稿」「基于当前文章另写一篇小红书版」），严禁改写当前文章，请返回：
{
  "action": "create",
  "suggestedPath": "可选：贴合文章库目录与 AGENTS.md 约定的相对保存路径（如 公众号/文章标题.md）",
  "title": "新文章主标题（不要带 # 号）",
  "content": "完整可直接发布的 Markdown 新文章正文（首行用 # 主标题）",
  "summary": "1~2 句话说明新稿切入角度与结构亮点"
}`
	}
	baseSysPrompt += "\n\n要求：修改当前文章时忠实保留原文核心事实、数据、专有名词与已有配图链接（如 ![...](assets/...)）；需要外部资料、公众号/X 文章详情或真实配图时请主动调用 web_search / fetch_url / download_file 或已启用的 MCP/本地工具。凡实际保存到文章库内的真实图片（含 download_file / MCP 导出截图 / 本地工具复制入库）都应直接写成 ![描述](相对路径) 嵌入正文；严禁虚构不存在的图片路径或 URL，仅对未准备好的建议配图用「> 📷 建议配图：…」文字提示。\n\n" + humanWritingBaseline
	sysPrompt := decorateSys(baseSysPrompt, true)

	var userMsg strings.Builder
	userMsg.WriteString("【用户要求】\n")
	userMsg.WriteString(cleanedInstruction)
	if mode == "auto" && len(ws.Dirs) > 0 {
		userMsg.WriteString("\n\n【当前文章库目录（仅在新建文章时用于建议路径）】\n")
		userMsg.WriteString(strings.Join(ws.Dirs, "、"))
	}
	userMsg.WriteString("\n\n【当前标题】\n")
	if title != "" {
		userMsg.WriteString(title)
	} else {
		userMsg.WriteString("（未设置标题）")
	}
	userMsg.WriteString("\n\n【当前 Markdown 正文】\n")
	userMsg.WriteString(content)
	appendContextRefsToUserMsg(&userMsg, contextRefs)
	if preFetchedBlock != "" {
		userMsg.WriteString("\n\n【已自动预抓取指令中的外部链接（含公众号/X/网页正文与图片清单）】")
		userMsg.WriteString(preFetchedBlock)
	}

	msgs := appendArticleHistory(nil, req.History)
	msgs = append(msgs, providers.ChatMessage{Role: "user", Content: userMsg.String()})

	chatRes, err := s.executeHostChatWithResearchLoop(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(req.TextModelRef),
		Scene:      "articleEdit",
		Capability: "text",
		System:     sysPrompt,
		SkillIDs:   activeIDs,
		Messages:   msgs,
		JSONMode:   true,
		MaxTokens:  8192,
		SessionKey: strings.TrimSpace(req.SessionKey),
		WorkDir:    vaultDir,
		ToolMode:   toolMode,
	}, tracker)
	if err != nil {
		return nil, err
	}

	rawReply, _ := chatRes["text"].(string)
	parsed := parseArticleEditSmartOutput(rawReply, title, content)
	if parsed.noEdit && strings.TrimSpace(parsed.reply) != "" {
		return attachChatMeta(attachWorkspaceMeta(map[string]any{
			"ok":         true,
			"mode":       "advise",
			"reply":      strings.TrimSpace(parsed.reply),
			"usedSkills": usedSkills,
		}), chatRes), nil
	}
	if mode == "auto" && strings.EqualFold(parsed.action, "create") && strings.TrimSpace(parsed.content) != "" {
		cleanTitle := strings.TrimSpace(strings.TrimLeft(parsed.title, "# \t"))
		suggestedPath := sanitizeSuggestedArticlePath(parsed.suggestedPath, firstStr(cleanTitle, "未命名新文章"))
		extraFiles := collectTrackerSavedFiles(tracker)
		sanitizedContent, resolvedImages := sanitizeHallucinatedImagesWithMeta(
			parsed.content, vaultDir, req.ActiveFile, suggestedPath, content, cleanedInstruction, contextRefs, extraFiles,
		)
		if cleanTitle == "" {
			cleanTitle = extractMarkdownTitle(sanitizedContent, "未命名新文章.md")
			if suggestedPath == "" {
				suggestedPath = sanitizeSuggestedArticlePath(parsed.suggestedPath, cleanTitle)
			}
		}
		sum := strings.TrimSpace(parsed.summary)
		if sum == "" || sum == "已完成文章修改" {
			sum = "已完成新文章初稿"
		}
		resp := map[string]any{
			"ok":         true,
			"mode":       "write",
			"title":      cleanTitle,
			"content":    sanitizedContent,
			"summary":    sum,
			"usedSkills": usedSkills,
		}
		if suggestedPath != "" {
			resp["suggestedPath"] = suggestedPath
		}
		if len(resolvedImages) > 0 {
			resp["resolvedImages"] = resolvedImages
		}
		return attachChatMeta(attachWorkspaceMeta(resp), chatRes), nil
	}
	if strings.TrimSpace(parsed.content) == "" {
		return nil, bad("AI 返回的修改结果为空，请重试或换个文本模型")
	}

	return attachChatMeta(attachWorkspaceMeta(map[string]any{
		"ok":         true,
		"mode":       "edit",
		"title":      parsed.title,
		"content":    parsed.content,
		"summary":    parsed.summary,
		"usedSkills": usedSkills,
	}), chatRes), nil
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// isBlankArticleContent reports whether content has no real body text yet
// (empty or only a single bare Markdown heading line such as "# 未命名文章").
func isBlankArticleContent(content string) bool {
	trimmed := strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	if trimmed == "" {
		return true
	}
	lines := strings.Split(trimmed, "\n")
	nonEmpty := make([]string, 0, len(lines))
	for _, ln := range lines {
		if t := strings.TrimSpace(ln); t != "" {
			nonEmpty = append(nonEmpty, t)
		}
	}
	if len(nonEmpty) == 1 && strings.HasPrefix(nonEmpty[0], "#") {
		return true
	}
	return false
}

func describeWriteGenre(genre string) string {
	switch strings.ToLower(strings.TrimSpace(genre)) {
	case "wechat":
		return "微信公众号深度文章（观点清晰、层层递进、节奏张弛、适合长文阅读）"
	case "xhs":
		return "小红书干货图文文案（开头抓人、短句分段、信息密度高、要点清晰）"
	case "essay":
		return "个人观点随笔（自然克制、有思考温度与生活切面，忌公文腔）"
	case "tutorial":
		return "实操指南与教程（步骤明确、前提与避坑清晰、可直接照做）"
	case "story":
		return "故事特写与叙事长文（场景感强、人物细节具体、有起承转合和余味）"
	default:
		return ""
	}
}

func describeWriteLength(length string) string {
	switch strings.ToLower(strings.TrimSpace(length)) {
	case "short":
		return "短篇（约 600~1000 字，精炼聚焦）"
	case "medium":
		return "中篇（约 1500~2200 字，论证与案例充分）"
	case "long":
		return "深度长文（约 2800~4000 字，层次展开扎实）"
	default:
		return ""
	}
}

func extractSuggestedTitleFromOutline(md, fallback string) string {
	for _, rawLine := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		ln := strings.TrimSpace(rawLine)
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, "# ") {
			cand := strings.TrimSpace(strings.TrimPrefix(ln, "# "))
			if cand != "" {
				return cand
			}
		}
		// Match first numbered or bulleted candidate under "备选标题" (e.g. "1. 《...》" or "- **...**")
		if strings.HasPrefix(ln, "1.") || strings.HasPrefix(ln, "1、") {
			cand := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(ln, "1."), "1、"))
			cand = strings.Trim(cand, "*`「」《》“”\" ")
			if idx := strings.IndexAny(cand, "（("); idx > 4 {
				cand = strings.TrimSpace(cand[:idx])
			}
			if cand != "" && len([]rune(cand)) <= 48 {
				return cand
			}
		}
	}
	return strings.TrimSpace(fallback)
}

func stripJSONCandidate(raw string) string {
	if repaired, ok := extractAndRepairJSON(raw); ok && repaired != "" {
		return repaired
	}
	cand, _ := extractBalancedJSON(raw)
	return strings.TrimSpace(cand)
}

// extractSelectionContextWindow returns up to radius runes immediately before and
// after the selected passage in content so the model has local flow context without
// ever receiving the full article (#145).
func extractSelectionContextWindow(content, selection string, startHint, endHint, radius int) (before, after string) {
	if content == "" || selection == "" || radius <= 0 {
		return "", ""
	}
	runes := []rune(content)
	selRunes := []rune(selection)
	sIdx, eIdx := -1, -1

	// Prefer caller-provided rune or JS UTF-16 code-unit offsets when they align with selection.
	if startHint >= 0 && endHint > startHint {
		if endHint <= len(runes) && strings.TrimSpace(string(runes[startHint:endHint])) == selection {
			sIdx, eIdx = startHint, endHint
		} else if rs, re, ok := utf16RangeToRuneRange(runes, startHint, endHint); ok && strings.TrimSpace(string(runes[rs:re])) == selection {
			sIdx, eIdx = rs, re
		}
	}
	if sIdx < 0 {
		if byteIdx := strings.Index(content, selection); byteIdx >= 0 {
			sIdx = len([]rune(content[:byteIdx]))
			eIdx = sIdx + len(selRunes)
		}
	}
	if sIdx < 0 {
		return "", ""
	}
	bStart := sIdx - radius
	if bStart < 0 {
		bStart = 0
	}
	aEnd := eIdx + radius
	if aEnd > len(runes) {
		aEnd = len(runes)
	}
	before = strings.TrimSpace(string(runes[bStart:sIdx]))
	after = strings.TrimSpace(string(runes[eIdx:aEnd]))
	return before, after
}

func utf16RangeToRuneRange(runes []rune, startU16, endU16 int) (int, int, bool) {
	if startU16 < 0 || endU16 <= startU16 {
		return -1, -1, false
	}
	u16 := 0
	rs, re := -1, -1
	for i, r := range runes {
		if u16 == startU16 {
			rs = i
		}
		if r > 0xFFFF {
			u16 += 2
		} else {
			u16++
		}
		if u16 == endU16 {
			re = i + 1
			break
		}
	}
	if rs >= 0 && re > rs {
		return rs, re, true
	}
	return -1, -1, false
}

// stripEchoedSelectionContext trims unchanged surrounding context if a model
// accidentally echoed the beforeCtx/afterCtx excerpt around its rewritten passage.
func stripEchoedSelectionContext(rep, beforeCtx, afterCtx string) string {
	out := strings.TrimSpace(strings.ReplaceAll(rep, "\r\n", "\n"))
	if out == "" {
		return out
	}
	if b := strings.TrimSpace(beforeCtx); len([]rune(b)) >= 12 {
		if strings.HasPrefix(out, b) {
			trimmed := strings.TrimSpace(strings.TrimPrefix(out, b))
			if trimmed != "" {
				out = trimmed
			}
		} else {
			// Also handle echoing the last paragraph of beforeCtx.
			parts := strings.Split(b, "\n")
			lastLine := strings.TrimSpace(parts[len(parts)-1])
			if len([]rune(lastLine)) >= 12 && strings.HasPrefix(out, lastLine+"\n") {
				trimmed := strings.TrimSpace(strings.TrimPrefix(out, lastLine))
				if trimmed != "" {
					out = trimmed
				}
			}
		}
	}
	if a := strings.TrimSpace(afterCtx); len([]rune(a)) >= 12 {
		if strings.HasSuffix(out, a) {
			trimmed := strings.TrimSpace(strings.TrimSuffix(out, a))
			if trimmed != "" {
				out = trimmed
			}
		} else {
			parts := strings.Split(a, "\n")
			firstLine := strings.TrimSpace(parts[0])
			if len([]rune(firstLine)) >= 12 && strings.HasSuffix(out, "\n"+firstLine) {
				trimmed := strings.TrimSpace(strings.TrimSuffix(out, firstLine))
				if trimmed != "" {
					out = trimmed
				}
			}
		}
	}
	return out
}

func parseArticleSelectionOutput(raw, selection, beforeCtx, afterCtx string) (replacement, summary string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	candidate := stripJSONCandidate(trimmed)
	var parsed struct {
		Replacement string `json:"replacement"`
		Content     string `json:"content"`
		Text        string `json:"text"`
		Summary     string `json:"summary"`
	}
	if json.Unmarshal([]byte(candidate), &parsed) == nil {
		rep := firstStr(parsed.Replacement, parsed.Text, parsed.Content)
		if strings.TrimSpace(rep) != "" {
			sum := strings.TrimSpace(parsed.Summary)
			if sum == "" {
				sum = "已完成局部片段改写"
			}
			return stripEchoedSelectionContext(rep, beforeCtx, afterCtx), sum
		}
	}
	return stripEchoedSelectionContext(trimmed, beforeCtx, afterCtx), "已完成局部片段改写"
}

type articleEditSmartResult struct {
	action        string // "" | "reply" | "edit" | "create"
	noEdit        bool
	reply         string
	title         string
	suggestedPath string
	content       string
	summary       string
}

type articleEditPatch struct {
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

func parseArticleEditSmartOutput(raw, fallbackTitle, originalContent string) articleEditSmartResult {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return articleEditSmartResult{title: fallbackTitle}
	}
	candidate := stripJSONCandidate(trimmed)
	var parsed struct {
		Action        string             `json:"action"`
		NoEdit        bool               `json:"noEdit"`
		Reply         string             `json:"reply"`
		Title         string             `json:"title"`
		SuggestedPath string             `json:"suggestedPath"`
		Content       string             `json:"content"`
		Patches       []articleEditPatch `json:"patches"`
		Summary       string             `json:"summary"`
	}
	if json.Unmarshal([]byte(candidate), &parsed) == nil {
		act := strings.ToLower(strings.TrimSpace(parsed.Action))
		if (parsed.NoEdit || act == "reply") && strings.TrimSpace(parsed.Reply) != "" {
			return articleEditSmartResult{action: "reply", noEdit: true, reply: strings.TrimSpace(parsed.Reply)}
		}
		t := firstStr(strings.TrimSpace(parsed.Title), fallbackTitle)
		sum := firstStr(strings.TrimSpace(parsed.Summary), "已完成文章修改")
		if act != "create" && len(parsed.Patches) > 0 && strings.TrimSpace(originalContent) != "" {
			next := strings.ReplaceAll(originalContent, "\r\n", "\n")
			applied := 0
			for _, pt := range parsed.Patches {
				find := strings.ReplaceAll(pt.Find, "\r\n", "\n")
				rep := strings.ReplaceAll(pt.Replace, "\r\n", "\n")
				if find == "" {
					continue
				}
				if strings.Contains(next, find) {
					next = strings.Replace(next, find, rep, 1)
					applied++
				}
			}
			if applied > 0 {
				return articleEditSmartResult{action: "edit", title: t, content: next, summary: sum}
			}
		}
		if strings.TrimSpace(parsed.Content) != "" {
			return articleEditSmartResult{
				action:        act,
				title:         t,
				suggestedPath: strings.TrimSpace(parsed.SuggestedPath),
				content:       strings.ReplaceAll(parsed.Content, "\r\n", "\n"),
				summary:       sum,
			}
		}
		if strings.TrimSpace(parsed.Reply) != "" {
			return articleEditSmartResult{action: "reply", noEdit: true, reply: strings.TrimSpace(parsed.Reply)}
		}
	}
	t, c, s := parseArticleEditOutput(raw, fallbackTitle)
	return articleEditSmartResult{title: t, content: c, summary: s}
}

func parseArticleEditOutput(raw, fallbackTitle string) (title, content, summary string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallbackTitle, "", ""
	}
	candidate := stripJSONCandidate(trimmed)
	var parsed struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Summary string `json:"summary"`
	}
	if json.Unmarshal([]byte(candidate), &parsed) == nil && strings.TrimSpace(parsed.Content) != "" {
		t := strings.TrimSpace(parsed.Title)
		if t == "" {
			t = fallbackTitle
		}
		sum := strings.TrimSpace(parsed.Summary)
		if sum == "" {
			sum = "已完成文章修改"
		}
		return t, strings.ReplaceAll(parsed.Content, "\r\n", "\n"), sum
	}
	// Graceful fallback if the model returned plain Markdown directly.
	md := strings.ReplaceAll(trimmed, "\r\n", "\n")
	t := fallbackTitle
	if t == "" {
		t = extractMarkdownTitle(md, "未命名文章.md")
	}
	return t, md, "已完成文章修改"
}
