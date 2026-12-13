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
	Title        string                   `json:"title"`
	Content      string                   `json:"content"`
	Mode         string                   `json:"mode"` // "design" (default) | "html" | "sync_html" | "markdown" | "extract_skill"
	PreviousHTML string                   `json:"previousHtml,omitempty"`
	Blueprint    *articleTypesetBlueprint `json:"blueprint,omitempty"`
	Instruction  string                   `json:"instruction"`
	SkillIDs     []string                 `json:"skillIds"`
	TextModelRef string                   `json:"textModelRef"`
	CurrentTheme map[string]any           `json:"currentTheme"`
	ImageTokens  []string                 `json:"imageTokens"`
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
// JS event handlers while normalizing single-quoted style='...' attributes to
// double-quoted style="..." so {{FONT_FAMILY}} single quotes never break HTML (#308, #514).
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
	s = tsSingleStyleRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := tsSingleStyleRe.FindStringSubmatch(m)
		if len(sub) != 2 {
			return m
		}
		inner := strings.ReplaceAll(sub[1], `"`, `'`)
		return `style="` + inner + `"`
	})
	return strings.TrimSpace(s)
}

// normalizeThemeTokensInHTML converts literal hex colors that match the active
// currentTheme palette back into semantic {{TOKEN}} placeholders so the frontend
// can dynamically re-skin AI-generated HTML with any theme or accent color (#308).
func normalizeThemeTokensInHTML(htmlStr string, currentTheme map[string]any) string {
	if strings.TrimSpace(htmlStr) == "" || len(currentTheme) == 0 {
		return htmlStr
	}
	out := htmlStr
	seenHex := map[string]bool{}
	replaceColor := func(field, token string, bgOnly bool) {
		raw := strings.ToLower(strings.TrimSpace(asString(currentTheme[field])))
		if !hexColorRe.MatchString(raw) || seenHex[raw] {
			return
		}
		// Never blindly replace pure white (#ffffff/#fff) across text colors;
		// only replace it inside background/background-color properties.
		isPureWhite := raw == "#ffffff" || raw == "#fff"
		if isPureWhite && !bgOnly {
			return
		}
		seenHex[raw] = true
		if bgOnly {
			re := regexp.MustCompile(`(?i)(background(?:-color)?\s*:\s*)` + regexp.QuoteMeta(raw) + `\b`)
			out = re.ReplaceAllString(out, "${1}"+token)
			return
		}
		re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(raw) + `\b`)
		out = re.ReplaceAllString(out, token)
	}
	// Replace most distinctive colors first so accent/card tints take priority.
	replaceColor("accent", "{{ACCENT}}", false)
	replaceColor("quoteBg", "{{QUOTE_BG}}", true)
	replaceColor("tableHeadBg", "{{TABLE_HEAD_BG}}", true)
	replaceColor("border", "{{BORDER}}", false)
	replaceColor("codeBg", "{{CODE_BG}}", true)
	replaceColor("codeText", "{{CODE_TEXT}}", false)
	replaceColor("muted", "{{MUTED}}", false)
	replaceColor("text", "{{TEXT}}", false)
	replaceColor("bg", "{{BG}}", true)
	return out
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

func parseTypesetExtractSkillOutput(raw, fallbackName string) (name, desc, skillContent string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallbackName, "", ""
	}
	candidate := stripJSONCandidate(trimmed)
	var parsed struct {
		Name         string `json:"name"`
		Description  string `json:"description"`
		Desc         string `json:"desc"`
		SkillContent string `json:"skillContent"`
		Content      string `json:"content"`
	}
	if json.Unmarshal([]byte(candidate), &parsed) == nil {
		sc := firstStr(strings.TrimSpace(parsed.SkillContent), strings.TrimSpace(parsed.Content))
		if sc != "" {
			n := firstStr(strings.TrimSpace(parsed.Name), fallbackName, "自定义 AI 排版风格")
			if r := []rune(n); len(r) > 20 {
				n = string(r[:20])
			}
			d := firstStr(strings.TrimSpace(parsed.Description), strings.TrimSpace(parsed.Desc), "从满意的 AI 公众号排版提炼的可复用规范")
			if r := []rune(d); len(r) > 48 {
				d = string(r[:48])
			}
			return n, d, strings.ReplaceAll(sc, "\r\n", "\n")
		}
	}
	return firstStr(fallbackName, "自定义 AI 排版风格"), "从满意的 AI 公众号排版提炼的可复用规范", strings.ReplaceAll(trimmed, "\r\n", "\n")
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
	case "design", "html", "sync_html", "markdown", "extract_skill":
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

	case "html", "sync_html":
		isSync := mode == "sync_html"
		prevHTML := strings.TrimSpace(req.PreviousHTML)
		if isSync && prevHTML == "" && req.Blueprint == nil {
			return nil, bad("缺少需要同步的原始版式 HTML")
		}
		blocks := parseTypesetMarkdownBlocks(content)

		// Fast local recompile when syncing modified Markdown against a saved AI blueprint (0 LLM calls, <2ms, #514).
		if isSync && req.Blueprint != nil && cleanedInstruction == "" {
			htmlOut := compileTypesetBlueprintHTML(title, blocks, *req.Blueprint)
			htmlOut = appendHandrawTypesetCredit(htmlOut)
			htmlOut = normalizeThemeTokensInHTML(htmlOut, req.CurrentTheme)
			var missingTokens []string
			for _, tok := range req.ImageTokens {
				tok = strings.TrimSpace(tok)
				if tok != "" && !strings.Contains(htmlOut, tok) {
					missingTokens = append(missingTokens, tok)
				}
			}
			return map[string]any{
				"ok":                 true,
				"mode":               "sync_html",
				"html":               htmlOut,
				"blueprint":          req.Blueprint,
				"themeName":          firstStr(asString(req.CurrentTheme["name"]), "AI 定制版式"),
				"summary":            "已沿用原 AI 版式组件秒级同步最新正文与配图",
				"missingImageTokens": missingTokens,
				"usedSkills":         usedSkills,
				"source":             "blueprint_local",
			}, nil
		}

		var sysPrompt string
		var userMsg strings.Builder
		maxOutTokens := 6144

		if isSync {
			maxOutTokens = 8192
			sysPrompt = strings.TrimSpace(`你是微信公众号视觉排版同步助手。用户已经对文章做了精美的 AI 排版（见【现有版式 HTML 模板】），随后只修改了 Markdown 正文中的部分文字或段落。

铁律（必须严格遵守）：
1. 100% 保留【现有版式 HTML 模板】的整体视觉结构、所有 inline style="..."、卡片组件、标题装饰、以及 {{ACCENT}}、{{BG}}、{{TEXT}}、{{MUTED}}、{{QUOTE_BG}}、{{BORDER}}、{{FONT_FAMILY}}、{{FONT_SIZE}}、{{LINE_HEIGHT}}、{{IMG_RADIUS}}、{{IMG_SHADOW}} 等动态换肤占位符！
2. 仅根据【最新文章正文 Markdown】增量更新其中的文字、增删对应的段落/小标题/列表卡片，绝对不要重新设计或推翻原有版式风格！
3. 【图片占位符铁律】正文中若出现 {{IMG_0}}、{{IMG_1}} 等占位符，必须原样保留在 <img src="{{IMG_N}}" ... /> 中，严禁修改、删除或替换为其他链接！
4. 严格只输出一个 JSON 对象，字段如下：
{
  "themeName": "沿用原版式名称",
  "summary": "1 句话概括同步更新了哪些文字/段落",
  "html": "<section style=\"...\">同步后的完整公众号内联 HTML 模板</section>"
}`)
			userMsg.WriteString("【现有版式 HTML 模板（请保持其视觉结构与占位符，仅同步最新正文文字）】\n")
			userMsg.WriteString(prevHTML)
			userMsg.WriteString("\n\n")
			if len(req.CurrentTheme) > 0 {
				if rawCur, err := json.Marshal(req.CurrentTheme); err == nil {
					userMsg.WriteString("【当前选中的主题皮肤与排版参数】\n")
					userMsg.WriteString(string(rawCur))
					userMsg.WriteString("\n\n")
				}
			}
			if len(req.ImageTokens) > 0 {
				userMsg.WriteString("【必须原样保留的图片占位符清单】\n")
				userMsg.WriteString(strings.Join(req.ImageTokens, ", "))
				userMsg.WriteString("\n\n")
			}
			if title != "" {
				userMsg.WriteString("【文章标题】\n" + title + "\n\n")
			}
			userMsg.WriteString("【最新文章正文 Markdown（请将变更同步进现有版式 HTML）】\n")
			userMsg.WriteString(content)
		} else {
			// High-speed Blueprint compilation mode (#514): ask LLM ONLY for the
			// bespoke HTML design system & structural assignments (~500-900 tokens)
			// while Go deterministically renders 100% of prose, tables, code, and {{IMG_N}}.
			sysPrompt = strings.TrimSpace(`你是微信公众号顶级视觉排版架构师。为了秒级完成长文排版并 100% 零遗漏保留正文与配图，你**不需要重复抄写正文**——只需输出一份精炼的「微信公众号排版蓝图 JSON」，客户端引擎会立即用你的组件模板零损耗渲染全文。

铁律（必须严格遵守）：
1. 所有模板必须只使用微信兼容的内联 style="..."，严禁 <style>、<link>、<script>、<iframe>、class 外部样式、var(--*)。
2. 所有色彩和排版参数**必须使用以下动态换肤占位符**（深色按钮或胶囊里的反白文字固定用 #ffffff）：
   - {{ACCENT}} 强调主色、{{BG}} 页面底色、{{TEXT}} 正文色、{{MUTED}} 弱化/图注色、{{QUOTE_BG}} 引用/卡片浅底色、{{TABLE_HEAD_BG}} 表头底色、{{BORDER}} 边框线色、{{CODE_BG}} / {{CODE_TEXT}}、{{FONT_FAMILY}}、{{FONT_SIZE}}、{{LINE_HEIGHT}}、{{IMG_RADIUS}}、{{IMG_SHADOW}}
3. 根据文章题材、当前皮肤气质、用户要求与已挂载排版 Skill，精心设计每个核心 HTML 组件（注意正文槽位统一用 {{BODY}}、编号槽位用 {{NO}}，**严禁把 {{BODY}} 用作文字颜色**，文字颜色固定用 {{TEXT}}）：
   - h2Template：必须包含 {{BODY}}，可用 {{NO}}（自动填入 01、02… 如编号徽章、居中礼花线、胶囊条、杂志大数字栏）
   - h3Template：必须包含 {{BODY}}
   - quoteTemplate：必须包含 {{BODY}}（用于引用块与你标亮的金句卡片）
   - listItemTemplate：必须包含 {{BODY}}，可用 {{NO}}（用于列表/要点步骤卡片，如每行浅底色小卡片配圆点/序号）
   - dividerHtml：雅致的纯内联装饰分割线（使用 style="..." 双引号属性）
   - leadCardHtml 与 endingCardHtml：默认留空 ""！不要重复抄写文首正文；仅当用户要求或 Skill 明确需要「导读卡片/文末卡片」时才生成简短卡片 HTML（绝对不要放 {{BODY}}）
   - pStyle 与 strongStyle：只填纯 CSS 属性字符串（不要包 <p> 或 <strong> 标签）
   - highlightBlocks：纯字符串数组，例如 ["B4","B9"]（不要传对象），挑 1~2 个金句段落 ID
   - stepListBlocks：纯字符串数组，例如 ["B6"]（不要传对象），挑适合渲染为编号步骤卡片的 list 区块 ID
4. 严格只输出一个紧凑 JSON 对象（不要额外解释）：
{
  "themeName": "简短版式名（如 编号专栏杂志风）",
  "summary": "1 句话说明本次版式亮点",
  "blueprint": {
    "sectionStyle": "font-family:{{FONT_FAMILY}};font-size:{{FONT_SIZE}};line-height:{{LINE_HEIGHT}};color:{{TEXT}};background:{{BG}};padding:22px 20px 28px;letter-spacing:0.02em;word-break:break-word;box-sizing:border-box;",
    "leadCardHtml": "",
    "endingCardHtml": "",
    "h2Template": "<section style=\"margin:28px 0 14px;display:flex;align-items:center;gap:10px;\"><span style=\"display:inline-block;background:{{ACCENT}};color:#ffffff;font-size:12px;font-weight:700;padding:2px 8px;border-radius:4px;\">{{NO}}</span><h2 style=\"margin:0;font-size:17.5px;font-weight:700;line-height:1.4;color:{{TEXT}};\">{{BODY}}</h2></section>",
    "h3Template": "<h3 style=\"margin:20px 0 8px;font-size:15.5px;font-weight:700;line-height:1.45;color:{{ACCENT}};\">{{BODY}}</h3>",
    "pStyle": "margin:13px 0;color:{{TEXT}};line-height:{{LINE_HEIGHT}};letter-spacing:0.02em;",
    "strongStyle": "font-weight:700;color:{{ACCENT}};",
    "quoteTemplate": "<section style=\"margin:16px 0;padding:13px 16px;border-left:4px solid {{ACCENT}};background:{{QUOTE_BG}};border-radius:0 8px 8px 0;color:{{TEXT}};\">{{BODY}}</section>",
    "listItemTemplate": "<section style=\"margin:8px 0;padding:9px 12px;background:{{QUOTE_BG}};border-radius:6px;display:flex;align-items:flex-start;gap:8px;\"><span style=\"color:{{ACCENT}};font-weight:700;flex-shrink:0;\">{{NO}}</span><span style=\"color:{{TEXT}};line-height:1.65;\">{{BODY}}</span></section>",
    "dividerHtml": "<section style=\"margin:24px 0;text-align:center;color:{{ACCENT}};font-size:13px;letter-spacing:8px;opacity:0.5;\">✦ · ✦</section>",
    "insertDividerBeforeH2": true,
    "highlightBlocks": [],
    "stepListBlocks": []
  }
}`)
			if cleanedInstruction != "" {
				userMsg.WriteString("【用户排版要求】\n" + cleanedInstruction + "\n\n")
			} else if len(activeSkills) > 0 {
				userMsg.WriteString("【排版要求】\n请严格按照已启用的排版 Skill 规范，结合当前主题皮肤风格输出排版蓝图。\n\n")
			} else {
				userMsg.WriteString("【排版要求】\n请按一线头部公众号杂志编辑审美，结合文章题材与当前皮肤，输出层次分明、手机端透气好读的排版蓝图。\n\n")
			}
			if len(req.CurrentTheme) > 0 {
				if rawCur, err := json.Marshal(req.CurrentTheme); err == nil {
					userMsg.WriteString("【当前选中的主题皮肤与排版参数】\n")
					userMsg.WriteString(string(rawCur))
					userMsg.WriteString("\n\n")
				}
			}
			if title != "" {
				userMsg.WriteString("【文章标题】\n" + title + "\n\n")
			}
			skeleton := buildTypesetBlueprintSkeleton(blocks)
			userMsg.WriteString("【文章结构大纲与区块编号（供决定标题样式、highlightBlocks 与 stepListBlocks）】\n")
			userMsg.WriteString(skeleton)
			userMsg.WriteString("\n\n")
			leadSample := truncateRunes(content, 700)
			userMsg.WriteString("【文首节选（供提炼导读风格）】\n")
			userMsg.WriteString(leadSample)
		}

		chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.TextModelRef),
			Scene:      "articleEdit",
			Capability: "text",
			System:     sysPrompt,
			SkillIDs:   activeIDs,
			Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
			JSONMode:   true,
			MaxTokens:  maxOutTokens,
		})
		if err != nil {
			return nil, err
		}

		rawOut := asString(chatRes["text"])
		var htmlOut, themeName, summary string
		var usedBlueprint *articleTypesetBlueprint
		if !isSync {
			if bp, bpTheme, bpSummary, ok := parseTypesetBlueprintOutput(rawOut); ok {
				usedBlueprint = bp
				themeName = bpTheme
				summary = bpSummary
				htmlOut = compileTypesetBlueprintHTML(title, blocks, *bp)
			}
		}
		if htmlOut == "" {
			htmlOut, themeName, summary = parseTypesetHTMLOutput(rawOut)
		}
		if htmlOut == "" {
			return nil, bad("AI 未返回有效的公众号 HTML，请重试或换一个文本模型")
		}
		htmlOut = appendHandrawTypesetCredit(htmlOut)
		htmlOut = normalizeThemeTokensInHTML(htmlOut, req.CurrentTheme)
		var missingTokens []string
		for _, tok := range req.ImageTokens {
			tok = strings.TrimSpace(tok)
			if tok != "" && !strings.Contains(htmlOut, tok) {
				missingTokens = append(missingTokens, tok)
			}
		}
		out := map[string]any{
			"ok":                 true,
			"mode":               mode,
			"html":               htmlOut,
			"themeName":          themeName,
			"summary":            summary,
			"missingImageTokens": missingTokens,
			"usedSkills":         usedSkills,
		}
		if usedBlueprint != nil {
			out["blueprint"] = usedBlueprint
		}
		return attachChatMeta(out, chatRes), nil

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

	case "extract_skill":
		sysPrompt := strings.TrimSpace(`你是资深公众号视觉系统架构师。用户对 AI 刚刚排版出来的一篇微信公众号 HTML 效果非常满意，希望把这套排版风格提炼成一份**通用的、可复用的排版 Skill（SKILL.md）**，以后任何新文章挂载这个 Skill 都能稳定复刻出同样的视觉与版式风格。

硬性要求：
1. 必须抽离原文章的具体文字和故事内容，只提炼**版式结构、视觉规范与组件写法**！
2. 明确总结：整体气质、各级标题（H2/H3）的装饰结构与内联 CSS、正文段距与强调方式、金句/引用卡片样式、要点列表/步骤卡片样式、分割线/表格/图注风格。
3. 附带 2～4 个精简的核心 HTML 组件参考片段（如 H2 标题组件、引用/金句卡片组件、分割线/要点卡片），且所有颜色与字号必须使用动态主题占位符：{{ACCENT}}、{{BG}}、{{TEXT}}、{{MUTED}}、{{QUOTE_BG}}、{{TABLE_HEAD_BG}}、{{BORDER}}、{{FONT_SIZE}}、{{LINE_HEIGHT}}、{{IMG_RADIUS}}、{{IMG_SHADOW}}，这样未来换肤和调色依然生效！
4. 严格只输出一个 JSON 对象，字段如下：
{
  "name": "简短易记的中文风格名（4-10字）",
  "description": "一句话视觉亮点简介（12-28字）",
  "skillContent": "# 风格名\n\n完整可复用的 Markdown 格式排版 Skill 规范..."
}`)
		sampleHTML := content
		if r := []rune(sampleHTML); len(r) > 10000 {
			sampleHTML = string(r[:10000]) + "\n<!-- 后续正文略，请仅基于以上版式结构提炼通用排版规范 -->"
		}
		var userMsg strings.Builder
		if title != "" {
			userMsg.WriteString("【参考版式名称】\n")
			userMsg.WriteString(title)
			userMsg.WriteString("\n\n")
		}
		if cleanedInstruction != "" {
			userMsg.WriteString("【用户原本的排版提示词】\n")
			userMsg.WriteString(cleanedInstruction)
			userMsg.WriteString("\n\n")
		}
		if len(req.CurrentTheme) > 0 {
			if rawCur, err := json.Marshal(req.CurrentTheme); err == nil {
				userMsg.WriteString("【当时搭配的主题皮肤】\n")
				userMsg.WriteString(string(rawCur))
				userMsg.WriteString("\n\n")
			}
		}
		userMsg.WriteString("【用户满意的公众号排版 HTML 样本】\n")
		userMsg.WriteString(sampleHTML)

		chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.TextModelRef),
			Scene:      "articleEdit",
			Capability: "text",
			System:     sysPrompt,
			Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
			JSONMode:   true,
		})
		if err != nil {
			return nil, err
		}
		skName, skDesc, skContent := parseTypesetExtractSkillOutput(asString(chatRes["text"]), title)
		if strings.TrimSpace(skContent) == "" {
			return nil, bad("提炼排版风格规范失败，请重试")
		}
		return attachChatMeta(map[string]any{
			"ok":           true,
			"mode":         "extract_skill",
			"name":         skName,
			"description":  skDesc,
			"skillContent": skContent,
		}, chatRes), nil
	}

	return nil, bad("不支持的排版模式")
}

const handrawTypesetCreditText = "本文由手绘风客户端完成排版"

func appendHandrawTypesetCredit(rawHTML string) string {
	trimmed := strings.TrimSpace(rawHTML)
	if trimmed == "" || strings.Contains(trimmed, handrawTypesetCreditText) {
		return rawHTML
	}
	creditHTML := `<p style="margin:24px 0 0;padding-top:12px;border-top:1px solid {{BORDER}};font-size:12px;line-height:1.6;color:{{MUTED}};text-align:center;letter-spacing:0.04em;">` + handrawTypesetCreditText + `</p>`
	lower := strings.ToLower(trimmed)
	if idx := strings.LastIndex(lower, "</section>"); idx >= 0 {
		return trimmed[:idx] + "\n" + creditHTML + "\n" + trimmed[idx:]
	}
	return trimmed + "\n" + creditHTML
}
