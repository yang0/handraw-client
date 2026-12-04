package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
)

type articleTypesetRequest struct {
	Title        string         `json:"title"`
	Content      string         `json:"content"`
	Mode         string         `json:"mode"` // "design" (default) | "html" | "markdown"
	Instruction  string         `json:"instruction"`
	SkillIDs     []string       `json:"skillIds"`
	TextModelRef string         `json:"textModelRef"`
	CurrentTheme map[string]any `json:"currentTheme"`
	ImageTokens  []string       `json:"imageTokens"`
}

type articleTypesetThemeSpec struct {
	Name         string  `json:"name"`
	Desc         string  `json:"desc"`
	Accent       string  `json:"accent"`
	Bg           string  `json:"bg"`
	Text         string  `json:"text"`
	Muted        string  `json:"muted"`
	QuoteBg      string  `json:"quoteBg"`
	TableHeadBg  string  `json:"tableHeadBg"`
	Border       string  `json:"border"`
	CodeBg       string  `json:"codeBg"`
	CodeText     string  `json:"codeText"`
	HeadingStyle string  `json:"headingStyle"`
	FontFamily   string  `json:"fontFamily"`
	FontSize     int     `json:"fontSize"`
	LineHeight   float64 `json:"lineHeight"`
	ImgRadius    int     `json:"imgRadius"`
	ImgShadow    *bool   `json:"imgShadow,omitempty"`
	ShowCaption  *bool   `json:"showCaption,omitempty"`
	LinkMode     string  `json:"linkMode"`
}

var (
	hexColorRe          = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	scriptTagBlockRe    = regexp.MustCompile(`(?is)<script\b[^>]*>[\s\S]*?</script>`)
	styleTagBlockRe     = regexp.MustCompile(`(?is)<style\b[^>]*>[\s\S]*?</style>`)
	iframeTagBlockRe    = regexp.MustCompile(`(?is)<iframe\b[^>]*>[\s\S]*?</iframe>`)
	inlineEventAttrRe   = regexp.MustCompile(`(?i)\s+on[a-z0-9_-]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	javascriptProtoRe   = regexp.MustCompile(`(?i)javascript\s*:`)
	htmlFenceExtractRe  = regexp.MustCompile("(?is)```(?:html)?\\s*([\\s\\S]*?)```")
)

func sanitizeHexColor(raw, fallback string) string {
	s := strings.TrimSpace(raw)
	if hexColorRe.MatchString(s) {
		return strings.ToLower(s)
	}
	return fallback
}

func normalizeTypesetThemeSpec(in articleTypesetThemeSpec) articleTypesetThemeSpec {
	out := in
	out.Name = strings.TrimSpace(out.Name)
	if out.Name == "" {
		out.Name = "AI 定制主题"
	}
	if r := []rune(out.Name); len(r) > 16 {
		out.Name = string(r[:16])
	}
	out.Desc = strings.TrimSpace(out.Desc)
	if out.Desc == "" {
		out.Desc = "AI 按文章调性与排版 Skill 自动生成"
	}
	if r := []rune(out.Desc); len(r) > 36 {
		out.Desc = string(r[:36])
	}
	out.Accent = sanitizeHexColor(out.Accent, "#c84b31")
	out.Bg = sanitizeHexColor(out.Bg, "#fffdf9")
	out.Text = sanitizeHexColor(out.Text, "#2c2825")
	out.Muted = sanitizeHexColor(out.Muted, "#736b63")
	out.QuoteBg = sanitizeHexColor(out.QuoteBg, "#f9f4ec")
	out.TableHeadBg = sanitizeHexColor(out.TableHeadBg, "#f6efe5")
	out.Border = sanitizeHexColor(out.Border, "#e6ddd0")
	out.CodeBg = sanitizeHexColor(out.CodeBg, "#282421")
	out.CodeText = sanitizeHexColor(out.CodeText, "#f3ece2")

	switch strings.ToLower(strings.TrimSpace(out.HeadingStyle)) {
	case "bar", "pill", "center", "underline", "plain":
		out.HeadingStyle = strings.ToLower(strings.TrimSpace(out.HeadingStyle))
	default:
		out.HeadingStyle = "bar"
	}

	ff := strings.TrimSpace(out.FontFamily)
	ff = strings.ReplaceAll(ff, ";", "")
	ff = strings.ReplaceAll(ff, "<", "")
	ff = strings.ReplaceAll(ff, ">", "")
	if ff == "" {
		ff = "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
	}
	out.FontFamily = ff

	if out.FontSize < 13 || out.FontSize > 19 {
		out.FontSize = 15
	}
	if out.LineHeight < 1.45 || out.LineHeight > 2.2 {
		out.LineHeight = 1.75
	}
	if out.ImgRadius < 0 {
		out.ImgRadius = 0
	} else if out.ImgRadius > 20 {
		out.ImgRadius = 20
	}
	if out.ImgShadow == nil {
		v := true
		out.ImgShadow = &v
	}
	if out.ShowCaption == nil {
		v := true
		out.ShowCaption = &v
	}
	if strings.ToLower(strings.TrimSpace(out.LinkMode)) == "accent" {
		out.LinkMode = "accent"
	} else {
		out.LinkMode = "plain"
	}
	return out
}

// sanitizeWechatTypesetHTML removes active script/style/iframe tags and inline
// JS event handlers while preserving inline CSS formatting safe for WeChat MP (#308).
func sanitizeWechatTypesetHTML(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = scriptTagBlockRe.ReplaceAllString(s, "")
	s = styleTagBlockRe.ReplaceAllString(s, "")
	s = iframeTagBlockRe.ReplaceAllString(s, "")
	s = inlineEventAttrRe.ReplaceAllString(s, "")
	s = javascriptProtoRe.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

func parseTypesetDesignOutput(raw string) (articleTypesetThemeSpec, string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return articleTypesetThemeSpec{}, "", false
	}
	candidate := stripJSONCandidate(trimmed)
	var envelope struct {
		Theme   *articleTypesetThemeSpec `json:"theme"`
		Summary string                   `json:"summary"`
		// Also support flat fields if the model omitted the nested "theme" wrapper.
		articleTypesetThemeSpec
	}
	if err := json.Unmarshal([]byte(candidate), &envelope); err != nil {
		return articleTypesetThemeSpec{}, "", false
	}
	spec := envelope.articleTypesetThemeSpec
	if envelope.Theme != nil {
		spec = *envelope.Theme
	}
	if spec.Accent == "" && spec.Bg == "" && spec.Name == "" {
		return articleTypesetThemeSpec{}, "", false
	}
	summary := strings.TrimSpace(envelope.Summary)
	if summary == "" {
		summary = "已根据文章调性与排版 Skill 生成定制主题配色"
	}
	return normalizeTypesetThemeSpec(spec), summary, true
}

func parseTypesetHTMLOutput(raw string) (htmlOut, themeName, summary string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", ""
	}
	candidate := stripJSONCandidate(trimmed)
	var parsed struct {
		HTML      string `json:"html"`
		Content   string `json:"content"`
		ThemeName string `json:"themeName"`
		Summary   string `json:"summary"`
	}
	if json.Unmarshal([]byte(candidate), &parsed) == nil {
		h := firstStr(strings.TrimSpace(parsed.HTML), strings.TrimSpace(parsed.Content))
		if strings.Contains(h, "<") && strings.Contains(h, ">") {
			return sanitizeWechatTypesetHTML(h),
				firstStr(strings.TrimSpace(parsed.ThemeName), "AI 定制排版"),
				firstStr(strings.TrimSpace(parsed.Summary), "已完成 AI 公众号内联 HTML 排版")
		}
	}
	if m := htmlFenceExtractRe.FindStringSubmatch(trimmed); len(m) == 2 && strings.Contains(m[1], "<") {
		return sanitizeWechatTypesetHTML(m[1]), "AI 定制排版", "已完成 AI 公众号内联 HTML 排版"
	}
	if strings.Contains(trimmed, "<section") || strings.Contains(trimmed, "<div") || strings.Contains(trimmed, "<p") {
		return sanitizeWechatTypesetHTML(trimmed), "AI 定制排版", "已完成 AI 公众号内联 HTML 排版"
	}
	return "", "", ""
}

func parseTypesetMarkdownOutput(raw string) (markdownOut, summary string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	candidate := stripJSONCandidate(trimmed)
	var parsed struct {
		Markdown string `json:"markdown"`
		Content  string `json:"content"`
		Summary  string `json:"summary"`
	}
	if json.Unmarshal([]byte(candidate), &parsed) == nil {
		md := firstStr(strings.TrimSpace(parsed.Markdown), strings.TrimSpace(parsed.Content))
		if md != "" {
			return strings.ReplaceAll(md, "\r\n", "\n"),
				firstStr(strings.TrimSpace(parsed.Summary), "已完成公众号段落与层级结构优化")
		}
	}
	return strings.ReplaceAll(trimmed, "\r\n", "\n"), "已完成公众号段落与层级结构优化"
}

func (s *Server) articleTypeset(w http.ResponseWriter, r *http.Request) (any, error) {
	var req articleTypesetRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	content := strings.ReplaceAll(req.Content, "\r\n", "\n")
	title := strings.TrimSpace(req.Title)
	if strings.TrimSpace(content) == "" && title == "" {
		return nil, bad("请先输入或打开文章内容后再使用 AI 辅助排版")
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "design", "html", "markdown":
	default:
		mode = "design"
	}

	instruction := strings.TrimSpace(req.Instruction)
	allSkills, _ := s.skillsManager().List()
	activeSkills, _, cleanedInstruction := resolveActiveSkills(allSkills, req.SkillIDs, instruction)
	usedSkills := make([]map[string]string, 0, len(activeSkills))
	activeIDs := make([]string, 0, len(activeSkills))
	for _, sk := range activeSkills {
		usedSkills = append(usedSkills, map[string]string{"id": sk.ID, "name": sk.Name})
		activeIDs = append(activeIDs, sk.ID)
	}

	switch mode {
	case "design":
		sysPrompt := strings.TrimSpace(`你是资深的微信公众号视觉设计师与排版专家。请结合文章主题气质、用户的排版要求以及已启用的排版 Skill 规范，为这篇文章量身定制一套高阅读体验的公众号排版主题参数。

硬性要求：
1. 配色必须具备良好对比度，适合微信公众号手机端浅色白纸/暖纸长文阅读（不要输出纯黑底网页）。
2. 所有颜色字段必须是标准 6 位十六进制颜色（如 #c84b31）。
3. headingStyle 只能是以下 5 选 1：bar（左竖条）、pill（彩色胶囊）、center（居中底线）、underline（底部色线）、plain（极简纯字）。
4. linkMode 只能是 plain 或 accent。
5. 严格只输出一个 JSON 对象，不要附加 markdown 围栏或多余说明，结构如下：
{
  "theme": {
    "name": "简短中文主题名（4-8字）",
    "desc": "一句话视觉亮点说明（12-26字）",
    "accent": "#c84b31",
    "bg": "#fffdf9",
    "text": "#2c2825",
    "muted": "#736b63",
    "quoteBg": "#f9f4ec",
    "tableHeadBg": "#f6efe5",
    "border": "#e6ddd0",
    "codeBg": "#282421",
    "codeText": "#f3ece2",
    "headingStyle": "bar",
    "fontFamily": "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif",
    "fontSize": 15,
    "lineHeight": 1.8,
    "imgRadius": 8,
    "imgShadow": true,
    "showCaption": true,
    "linkMode": "plain"
  },
  "summary": "1-2 句话解释为什么这套排版与配色适合当前文章与所选 Skill"
}`)
		excerpt := content
		if r := []rune(excerpt); len(r) > 2600 {
			excerpt = string(r[:2600]) + "\n……（后文省略）"
		}
		var userMsg strings.Builder
		if cleanedInstruction != "" {
			userMsg.WriteString("【用户排版要求】\n")
			userMsg.WriteString(cleanedInstruction)
			userMsg.WriteString("\n\n")
		} else if len(activeSkills) > 0 {
			userMsg.WriteString("【排版要求】\n请严格遵循已启用的排版 Skill 规范，提炼出最贴合的视觉主题参数。\n\n")
		} else {
			userMsg.WriteString("【排版要求】\n请根据文章题材与情绪调性，自动设计最适合公众号阅读的视觉主题与排版参数。\n\n")
		}
		if len(req.CurrentTheme) > 0 {
			if rawCur, err := json.Marshal(req.CurrentTheme); err == nil {
				userMsg.WriteString("【当前排版参考（可在此基础上演进或彻底焕新）】\n")
				userMsg.WriteString(string(rawCur))
				userMsg.WriteString("\n\n")
			}
		}
		if title != "" {
			userMsg.WriteString("【文章标题】\n")
			userMsg.WriteString(title)
			userMsg.WriteString("\n\n")
		}
		userMsg.WriteString("【文章内容节选】\n")
		userMsg.WriteString(excerpt)

		chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.TextModelRef),
			Scene:      "articleEdit",
			Capability: "text",
			System:     sysPrompt,
			SkillIDs:   activeIDs,
			Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
			JSONMode:   true,
		})
		if err != nil {
			return nil, err
		}
		themeSpec, summary, ok := parseTypesetDesignOutput(asString(chatRes["text"]))
		if !ok {
			return nil, bad("AI 未返回有效的排版主题 JSON，请重试或换一个文本模型")
		}
		return attachChatMeta(map[string]any{
			"ok":         true,
			"mode":       "design",
			"theme":      themeSpec,
			"summary":    summary,
			"usedSkills": usedSkills,
		}, chatRes), nil

	case "html":
		sysPrompt := strings.TrimSpace(`你是微信公众号顶级视觉排版引擎。请将用户提供的 Markdown 文章，结合已启用的排版 Skill 规范与用户要求，直接排版为**可直接粘贴到微信公众号后台的完整内联 CSS HTML**。

铁律（必须严格遵守）：
1. 微信公众号仅支持内联 style="..."！严禁使用 <style>、<link>、<script>、<iframe>、class 外部样式表、CSS 变量 var(--*)、position:fixed。
2. 根容器必须用 <section style="..."> 包裹；合理运用标题编号/胶囊/竖条装饰、金句卡片、要点清单、表格斑马纹、精致分割线、透气留白（行高 1.7~1.85、字号 15px 左右），兼顾手机端 375~414px 宽度阅读美感。
3. 严禁删减、省略、改写或总结正文内容！文章每一段文字都必须完整保留。
4. 【图片占位符铁律】正文中若出现 {{IMG_0}}、{{IMG_1}} 等占位符，必须原样保留在 <img src="{{IMG_N}}" style="display:block;max-width:100%;height:auto;margin:0 auto;border-radius:8px;" /> 中，绝对禁止修改、删除、合并或替换成其他链接！
5. 不要在正文开头重复输出文章标题（公众号会自动显示独立标题栏）。
6. 严格只输出一个 JSON 对象，字段如下：
{
  "themeName": "简短排版风格名（如 杂志专栏排版 / 暖纸深度长文）",
  "summary": "1-2 句话说明本次 AI 排版应用的视觉与结构亮点",
  "html": "<section style=\"...\">完整公众号内联 HTML</section>"
}`)
		var userMsg strings.Builder
		if cleanedInstruction != "" {
			userMsg.WriteString("【用户排版要求】\n")
			userMsg.WriteString(cleanedInstruction)
			userMsg.WriteString("\n\n")
		} else if len(activeSkills) > 0 {
			userMsg.WriteString("【排版要求】\n请严格按照已启用的排版 Skill 规范，输出精致的微信公众号内联 CSS HTML。\n\n")
		} else {
			userMsg.WriteString("【排版要求】\n请按照一线头部公众号编辑审美，结合文章题材输出精致、层次分明、手机端易读的公众号内联 CSS HTML。\n\n")
		}
		if len(req.ImageTokens) > 0 {
			userMsg.WriteString("【必须原样保留的图片占位符清单】\n")
			userMsg.WriteString(strings.Join(req.ImageTokens, ", "))
			userMsg.WriteString("\n\n")
		}
		if title != "" {
			userMsg.WriteString("【文章标题（仅用于把握风格，不要在正文开头重复输出 H1）】\n")
			userMsg.WriteString(title)
			userMsg.WriteString("\n\n")
		}
		userMsg.WriteString("【文章正文 Markdown（请完整保留所有文字与图片占位符）】\n")
		userMsg.WriteString(content)

		chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.TextModelRef),
			Scene:      "articleEdit",
			Capability: "text",
			System:     sysPrompt,
			SkillIDs:   activeIDs,
			Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
			JSONMode:   true,
		})
		if err != nil {
			return nil, err
		}
		htmlOut, themeName, summary := parseTypesetHTMLOutput(asString(chatRes["text"]))
		if htmlOut == "" {
			return nil, bad("AI 未返回有效的公众号 HTML，请重试或换一个文本模型")
		}
		var missingTokens []string
		for _, tok := range req.ImageTokens {
			tok = strings.TrimSpace(tok)
			if tok != "" && !strings.Contains(htmlOut, tok) {
				missingTokens = append(missingTokens, tok)
			}
		}
		return attachChatMeta(map[string]any{
			"ok":                 true,
			"mode":               "html",
			"html":               htmlOut,
			"themeName":          themeName,
			"summary":            summary,
			"missingImageTokens": missingTokens,
			"usedSkills":         usedSkills,
		}, chatRes), nil

	case "markdown":
		sysPrompt := strings.TrimSpace(`你是资深公众号排版编辑。请结合已启用的排版 Skill 规范与用户要求，仅优化文章的 Markdown 排版结构与阅读节奏，使其非常适合微信手机端扫读。

铁律（必须严格遵守）：
1. 忠实保留原文观点、数据、案例、语气和全部事实，禁止杜撰或删除核心段落。
2. 所有已有的图片语法（![...](...)、![[...]]）与链接必须原样保留，不得删改路径！
3. 重点做排版结构优化：拆分过长自然段（手机端每段 2-4 句为宜）、补齐或梳理清晰的小标题层级（## / ###）、将金句/核心结论提炼为引用块（> ）或加粗（**...**）、将并列要点整理为列表。
4. 严格只输出一个 JSON 对象，字段如下：
{
  "summary": "1-2 句话总结本次排版结构优化点",
  "markdown": "优化后的完整 Markdown 正文"
}`)
		var userMsg strings.Builder
		if cleanedInstruction != "" {
			userMsg.WriteString("【用户排版要求】\n")
			userMsg.WriteString(cleanedInstruction)
			userMsg.WriteString("\n\n")
		} else {
			userMsg.WriteString("【排版要求】\n请优化分段长短、小标题层次、引用块与加粗强调，提升微信手机端阅读节奏。\n\n")
		}
		if title != "" {
			userMsg.WriteString(fmt.Sprintf("【文章标题】\n%s\n\n", title))
		}
		userMsg.WriteString("【原始 Markdown】\n")
		userMsg.WriteString(content)

		chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.TextModelRef),
			Scene:      "articleEdit",
			Capability: "text",
			System:     sysPrompt,
			SkillIDs:   activeIDs,
			Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
			JSONMode:   true,
		})
		if err != nil {
			return nil, err
		}
		mdOut, summary := parseTypesetMarkdownOutput(asString(chatRes["text"]))
		if strings.TrimSpace(mdOut) == "" {
			return nil, bad("AI 返回的排版结果为空，请重试")
		}
		return attachChatMeta(map[string]any{
			"ok":         true,
			"mode":       "markdown",
			"markdown":   mdOut,
			"summary":    summary,
			"usedSkills": usedSkills,
		}, chatRes), nil
	}

	return nil, bad("不支持的排版模式")
}
