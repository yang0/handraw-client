package server

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/yang0/handraw-client/internal/providers"
)

const (
	defaultToolLoopRuneBudget = 48000
	compactedToolResultLimit  = 360
)

// estimateTextTokens provides a lightweight token estimate tuned for mixed Chinese/English text (#439, #441).
func estimateTextTokens(text string) int {
	if text == "" {
		return 0
	}
	var cjk, other int
	for _, r := range text {
		if unicode.Is(unicode.Han, r) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF) {
			cjk++
		} else {
			other++
		}
	}
	est := int(float64(cjk)*0.75 + float64(other)*0.28)
	if est == 0 && len(text) > 0 {
		return 1
	}
	return est
}

func messageTextLen(m providers.ChatMessage) (string, int) {
	s, _ := m.Content.(string)
	return s, len([]rune(s))
}

func estimateMessagesTokens(system string, msgs []providers.ChatMessage) int {
	total := estimateTextTokens(system)
	for _, m := range msgs {
		if s, ok := m.Content.(string); ok {
			total += estimateTextTokens(s) + 4
		}
		for _, tc := range m.ToolCalls {
			total += estimateTextTokens(tc.Function.Name) + estimateTextTokens(tc.Function.Arguments) + 8
		}
	}
	return total
}

// compactToolLoopMessages prunes verbose older tool outputs inside a long multi-hop
// tool execution loop while preserving the initial user prompt and the latest 2 hops (#441).
func compactToolLoopMessages(msgs []providers.ChatMessage, maxBudgetRunes int) ([]providers.ChatMessage, int) {
	if maxBudgetRunes <= 0 {
		maxBudgetRunes = defaultToolLoopRuneBudget
	}
	totalRunes := 0
	for _, m := range msgs {
		_, n := messageTextLen(m)
		totalRunes += n
	}
	if totalRunes <= maxBudgetRunes || len(msgs) <= 5 {
		return msgs, 0
	}

	out := append([]providers.ChatMessage(nil), msgs...)
	keepTail := 4
	protectUntil := len(out) - keepTail
	pruned := 0

	for i := 1; i < protectUntil && totalRunes > maxBudgetRunes; i++ {
		s, rLen := messageTextLen(out[i])
		if rLen <= compactedToolResultLimit+80 {
			continue
		}
		isToolTurn := out[i].Role == "tool" ||
			(out[i].Role == "user" && strings.HasPrefix(strings.TrimSpace(s), "【工具执行结果】"))
		if !isToolTurn {
			continue
		}
		runes := []rune(strings.TrimSpace(s))
		head := string(runes[:compactedToolResultLimit])
		replaced := fmt.Sprintf("[已自动压缩较早工具输出 · 原 %d 字，仅保留前段摘录]\n%s…", rLen, head)
		out[i].Content = replaced
		totalRunes -= rLen - len([]rune(replaced))
		pruned++
	}
	return out, pruned
}

func buildDeterministicHistoryDigest(turns []articleEditHistoryTurn) string {
	var sb strings.Builder
	sb.WriteString("### 历史对话要点摘要\n")
	for i, h := range turns {
		roleLabel := "用户"
		if strings.EqualFold(h.Role, "assistant") {
			roleLabel = "助手"
		}
		clean := strings.TrimSpace(strings.ReplaceAll(h.Content, "\r\n", "\n"))
		clean = strings.ReplaceAll(clean, "\n", " ")
		runes := []rune(clean)
		if len(runes) > 120 {
			clean = string(runes[:120]) + "…"
		}
		if clean != "" {
			sb.WriteString(fmt.Sprintf("%d. **%s**：%s\n", i+1, roleLabel, clean))
		}
	}
	return strings.TrimSpace(sb.String())
}

func (s *Server) articleCompact(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Title        string                   `json:"title"`
		History      []articleEditHistoryTurn `json:"history"`
		TextModelRef string                   `json:"textModelRef"`
		SessionKey   string                   `json:"sessionKey"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	cleanTurns := make([]articleEditHistoryTurn, 0, len(req.History))
	var transcript strings.Builder
	beforeTokens := 0
	for _, h := range req.History {
		role := strings.ToLower(strings.TrimSpace(h.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		txt := strings.TrimSpace(h.Content)
		if txt == "" {
			continue
		}
		cleanTurns = append(cleanTurns, articleEditHistoryTurn{Role: role, Content: txt})
		beforeTokens += estimateTextTokens(txt)
		label := "用户"
		if role == "assistant" {
			label = "AI 助手"
		}
		runes := []rune(txt)
		if len(runes) > 2200 {
			txt = string(runes[:2200]) + "…"
		}
		transcript.WriteString(fmt.Sprintf("【%s】\n%s\n\n", label, txt))
	}
	if len(cleanTurns) == 0 {
		return nil, bad("没有可压缩的对话历史")
	}

	var userPrompt strings.Builder
	if t := strings.TrimSpace(req.Title); t != "" {
		userPrompt.WriteString("当前文章标题：" + t + "\n\n")
	}
	userPrompt.WriteString("请将以下历史对话压缩为一份高信息密度的结构化上下文摘要（Markdown，控制在 400~600 字以内），用于后续多轮协作。\n必须保留：\n1. 已确认的目标、写作风格、受众或约束条件；\n2. 已经核实过的关键事实、数据、本地文件路径、MCP/命令执行结果；\n3. 尚未完成或待跟进的事项。\n去除寒暄与重复过程，直接输出摘要正文。\n\n【待压缩对话】\n")
	userPrompt.WriteString(transcript.String())

	chatRes, err := s.executeHostChat(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(req.TextModelRef),
		Scene:      "articleEdit",
		Capability: "text",
		System:     "你是精准的对话上下文压缩器。只保留对后续协作真正有用的决策、事实、路径、工具结果和待办，用简洁中文 Markdown 输出。",
		Messages:   []providers.ChatMessage{{Role: "user", Content: userPrompt.String()}},
		JSONMode:   false,
		MaxTokens:  1200,
	})

	summary := ""
	source := "fallback"
	model := ""
	if err == nil {
		summary = strings.TrimSpace(asString(chatRes["text"]))
		source = asString(chatRes["source"])
		model = firstStr(asString(chatRes["model"]), asString(chatRes["service"]))
	}
	if summary == "" {
		summary = buildDeterministicHistoryDigest(cleanTurns)
	}
	afterTokens := estimateTextTokens(summary)

	return map[string]any{
		"ok":             true,
		"summary":        summary,
		"compactedTurns": len(cleanTurns),
		"beforeTokens":   beforeTokens,
		"afterTokens":    afterTokens,
		"source":         source,
		"model":          model,
	}, nil
}
