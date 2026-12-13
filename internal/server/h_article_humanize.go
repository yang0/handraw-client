package server

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
)

type articleHumanizeRequest struct {
	Title        string `json:"title"`
	Content      string `json:"content"`
	Intensity    string `json:"intensity"` // gentle | medium | deep
	TextModelRef string `json:"textModelRef"`
}

var (
	humanizeImgRe      = regexp.MustCompile(`!\[[^\]]*\]\([^)\r\n]+\)`)
	humanizeWikiImgRe  = regexp.MustCompile(`!\[\[[^\[\]\r\n]+\]\]`)
	humanizeFenceRe    = regexp.MustCompile("(?s)```[\\s\\S]*?```")
)

// protectMarkdownTokens replaces image tags and fenced code blocks with
// opaque sentinels so the LLM rewrite never drops or alters local asset paths (#508).
func protectMarkdownTokens(src string) (string, map[string]string) {
	tokens := map[string]string{}
	idx := 0
	stash := func(match string) string {
		idx++
		key := fmt.Sprintf("[[HANDRAW_KEEP_%d]]", idx)
		tokens[key] = match
		return key
	}
	out := humanizeFenceRe.ReplaceAllStringFunc(src, stash)
	out = humanizeImgRe.ReplaceAllStringFunc(out, stash)
	out = humanizeWikiImgRe.ReplaceAllStringFunc(out, stash)
	return out, tokens
}

func restoreMarkdownTokens(rewritten string, tokens map[string]string) (string, int) {
	out := rewritten
	missing := 0
	for key, orig := range tokens {
		if strings.Contains(out, key) {
			out = strings.ReplaceAll(out, key, orig)
		} else {
			missing++
		}
	}
	return out, missing
}

func stripOuterMarkdownFence(text string) string {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) >= 2 && strings.HasPrefix(strings.TrimSpace(lines[len(lines)-1]), "```") {
		return strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
	}
	return s
}

func (s *Server) articleHumanize(w http.ResponseWriter, r *http.Request) (any, error) {
	var req articleHumanizeRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return nil, bad("请先输入需要去 AI 味润色的正文内容")
	}
	if len([]rune(content)) > 24000 {
		return nil, bad("单次去 AI 味润色最多支持 24,000 字，请分段处理")
	}

	intensity := strings.ToLower(strings.TrimSpace(req.Intensity))
	var modeGuide string
	switch intensity {
	case "gentle":
		modeGuide = "【温和模式】保留原文结构和 90% 以上表达，仅清除明显 AI 腔连接词（如「值得注意的是」「总而言之」「不仅如此」「毫无疑问」「综上所述」「深刻地」「赋能」），把生硬的翻译腔改为自然中文口语。"
	case "deep":
		modeGuide = "【深度模式】在 100% 忠实于原事实、数据、观点与逻辑的前提下，彻底打散工整的三段式排比与公文套话，让句子长短错落、观点更干脆有温度，像一位真人在公众号/小红书与读者面对面分享。"
	default:
		intensity = "medium"
		modeGuide = "【标准模式】去掉常见 AI 写作痕迹（工整排比、空泛过渡句、每段末尾强行升华总结、机械列点），用更自然克制的真实作者语感重写，保留原文核心结构、事实与数据。"
	}

	protected, tokens := protectMarkdownTokens(content)

	sysPrompt := strings.Join([]string{
		"你是一位资深的中文编辑，擅长将带有 AI 写作痕迹的草稿润色成自然、克制、真诚的人类专栏文字。",
		modeGuide,
		"严格规则：",
		"1. 严禁虚构事实、数字、案例或改变原文核心结论。",
		"2. 必须原样保留所有形如 `[[HANDRAW_KEEP_1]]` 的占位符（包括其所在段落位置），绝对不能删除、修改或合并任何占位符。",
		"3. 保留原有的 Markdown 标题层级（# / ## / ###）、引用、列表和加粗结构，不要额外添加「当然！」「以下是润色后的版本」等任何开场白或结语。",
		"4. 直接输出润色后的完整正文。",
	}, "\n")

	userPrompt := protected
	if t := strings.TrimSpace(req.Title); t != "" {
		userPrompt = fmt.Sprintf("文章标题：%s\n\n待润色正文：\n%s", t, protected)
	}

	chatRes, err := s.executeHostChat(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(req.TextModelRef),
		Scene:      "articleEdit",
		Capability: "text",
		System:     sysPrompt,
		Messages: []providers.ChatMessage{
			{Role: "user", Content: userPrompt},
		},
		MaxTokens: 8192,
	})
	if err != nil {
		return nil, err
	}

	rawOut := stripOuterMarkdownFence(asString(chatRes["text"]))
	if rawOut == "" {
		return nil, bad("模型未返回有效润色结果，请重试")
	}

	restored, missing := restoreMarkdownTokens(rawOut, tokens)
	// If the model dropped any protected image/code sentinel, refuse silent data loss and append warning.
	warning := ""
	if missing > 0 {
		warning = fmt.Sprintf("检测到有 %d 处图片/代码块占位符未被模型完整保留，建议检查后再应用", missing)
	}

	out := map[string]any{
		"ok":             true,
		"intensity":      intensity,
		"text":           restored,
		"changed":        strings.TrimSpace(restored) != content,
		"protectedCount": len(tokens),
		"missingCount":   missing,
		"warning":        warning,
	}
	return attachChatMeta(out, chatRes), nil
}
