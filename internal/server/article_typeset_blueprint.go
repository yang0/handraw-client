package server

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"
)

// blueprintBlockRefs tolerates LLMs emitting either ["B1","B2"] or object
// descriptors without failing JSON unmarshaling (#514).
type blueprintBlockRefs []string

func (b *blueprintBlockRefs) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*b = nil
		return nil
	}
	var strList []string
	if json.Unmarshal(data, &strList) == nil {
		*b = strList
		return nil
	}
	var single string
	if json.Unmarshal(data, &single) == nil {
		if s := strings.TrimSpace(single); s != "" {
			*b = []string{s}
		}
		return nil
	}
	var rawList []json.RawMessage
	if json.Unmarshal(data, &rawList) == nil {
		out := make([]string, 0, len(rawList))
		for _, item := range rawList {
			var s string
			if json.Unmarshal(item, &s) == nil && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
				continue
			}
			var obj map[string]any
			if json.Unmarshal(item, &obj) == nil {
				if id := firstStr(asString(obj["id"]), asString(obj["blockId"]), asString(obj["block"])); id != "" {
					out = append(out, id)
				}
			}
		}
		*b = out
		return nil
	}
	*b = nil
	return nil
}

// articleTypesetBlueprint captures an AI-designed WeChat HTML visual system
// (components + structural block assignments) without forcing the LLM to
// regurgitate every body paragraph inside escaped JSON (#514).
type articleTypesetBlueprint struct {
	SectionStyle          string             `json:"sectionStyle,omitempty"`
	LeadCardHTML          string             `json:"leadCardHtml,omitempty"`
	EndingCardHTML        string             `json:"endingCardHtml,omitempty"`
	H2Template            string             `json:"h2Template,omitempty"`
	H3Template            string             `json:"h3Template,omitempty"`
	PStyle                string             `json:"pStyle,omitempty"`
	StrongStyle           string             `json:"strongStyle,omitempty"`
	QuoteTemplate         string             `json:"quoteTemplate,omitempty"`
	ListItemTemplate      string             `json:"listItemTemplate,omitempty"`
	DividerHTML           string             `json:"dividerHtml,omitempty"`
	InsertDividerBeforeH2 bool               `json:"insertDividerBeforeH2,omitempty"`
	HighlightBlocks       blueprintBlockRefs `json:"highlightBlocks,omitempty"`
	StepListBlocks        blueprintBlockRefs `json:"stepListBlocks,omitempty"`
	CustomBlocks          map[string]string  `json:"customBlocks,omitempty"`
}

type typesetBlockKind string

const (
	tbHeading   typesetBlockKind = "heading"
	tbCode      typesetBlockKind = "code"
	tbTable     typesetBlockKind = "table"
	tbHR        typesetBlockKind = "hr"
	tbImage     typesetBlockKind = "image"
	tbCallout   typesetBlockKind = "callout"
	tbQuote     typesetBlockKind = "blockquote"
	tbList      typesetBlockKind = "list"
	tbParagraph typesetBlockKind = "paragraph"
)

type typesetListItem struct {
	Text    string
	IsTask  bool
	Checked bool
}

type typesetBlock struct {
	ID           string
	Kind         typesetBlockKind
	Level        int
	Text         string
	Lang         string
	Headers      []string
	Rows         [][]string
	Ordered      bool
	Items        []typesetListItem
	CalloutKind  string
	CalloutTitle string
	Lines        []string
	ImgSrc       string
	ImgAlt       string
}

var (
	tsFrontmatterRe = regexp.MustCompile(`^---\r?\n[\s\S]*?\r?\n---\r?\n?`)
	tsFenceRe       = regexp.MustCompile(`^(?:` + "`{3,}" + `|~{3,})(.*)$`)
	tsTableSepRe    = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)+\|?\s*$`)
	tsHeadingRe     = regexp.MustCompile(`^(#{1,6})\s+(.+)$`)
	tsHRRe          = regexp.MustCompile(`^(?:-{3,}|\*{3,}|_{3,})$`)
	tsImgMdRe       = regexp.MustCompile(`^!\[([^\]]*)\]\(([^)]+)\)$`)
	tsImgWikiRe     = regexp.MustCompile(`^!\[\[([^\[\]|]+?)(?:\|([^\[\]]*))?\]\]$`)
	tsQuoteLineRe   = regexp.MustCompile(`^\s*>\s?(.*)$`)
	tsCalloutHeadRe = regexp.MustCompile(`^\[!([a-zA-Z]+)\](?:[+-])?\s*(.*)$`)
	tsListLineRe    = regexp.MustCompile(`^\s*(?:[-*+]\s+|\d+\.\s+)(.*)$`)
	tsTaskItemRe    = regexp.MustCompile(`^\[([ xX])\]\s+(.+)$`)
	tsMarkSpanRe    = regexp.MustCompile(`(?i)<mark\s+style="background:\s*([^";]+);?"\s*>([\s\S]*?)</mark>`)
	tsWikiLinkRe    = regexp.MustCompile(`\[\[([^\[\]\r\n]+)\]\]`)
	tsExtLinkRe     = regexp.MustCompile(`\[([^\[\]\r\n]+)\]\((https?://[^\s)]+)\)`)
	tsInlineCodeRe  = regexp.MustCompile("`([^`\\r\\n]+)`")
	tsHighlightRe   = regexp.MustCompile(`==([^=\r\n]+)==`)
	tsBoldRe        = regexp.MustCompile(`\*\*([^*\r\n]+)\*\*`)
	tsStrikeRe      = regexp.MustCompile(`~~([^~\r\n]+)~~`)
	tsItalicRe      = regexp.MustCompile(`\*([^*\r\n]+)\*`)
	tsObsidianCmtRe = regexp.MustCompile(`%%[^%\r\n]+%%`)
	tsImgInlineRe   = regexp.MustCompile(`!\[([^\[\]\r\n]*)\]\(([^)\s]+)\)`)
	tsImgTokenRe    = regexp.MustCompile(`\{\{IMG_\d+\}\}`)
	tsImgExtRe      = regexp.MustCompile(`(?i)\.(?:png|jpe?g|webp|gif|svg|bmp|avif|ico)(?:[?#].*)?$`)
	tsStyleAttrRe    = regexp.MustCompile(`(?i)\bstyle\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	tsSingleStyleRe  = regexp.MustCompile(`(?i)\bstyle\s*=\s*'([^']*)'`)
	tsTagOrSlotRe    = regexp.MustCompile(`<[^>]*>|(?i)\{\{(?:BODY|TEXT|TITLE|CONTENT)\}\}`)
	tsBodyOnlySlotRe = regexp.MustCompile(`(?i)\{\{(?:BODY|TITLE|CONTENT)\}\}`)
	tsNumSlotRe      = regexp.MustCompile(`(?i)\{\{(?:NO|NUM|INDEX)\}\}`)
)

func splitTypesetTableRow(ln string) []string {
	s := strings.TrimSpace(ln)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	parts := strings.Split(s, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func cleanTypesetMdHref(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if idx := strings.IndexAny(s, " \t"); idx > 0 {
		rest := strings.TrimSpace(s[idx:])
		if strings.HasPrefix(rest, `"`) || strings.HasPrefix(rest, `'`) {
			s = strings.TrimSpace(s[:idx])
		}
	}
	return s
}

func parseTypesetMarkdownBlocks(content string) []typesetBlock {
	stripped := strings.ReplaceAll(content, "\r\n", "\n")
	stripped = tsFrontmatterRe.ReplaceAllString(stripped, "")
	lines := strings.Split(stripped, "\n")

	blocks := make([]typesetBlock, 0, 16)
	nextID := func() string { return fmt.Sprintf("B%d", len(blocks)) }

	i := 0
	for i < len(lines) {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			i++
			continue
		}

		// 1. Fenced code block
		if m := tsFenceRe.FindStringSubmatch(trimmed); m != nil {
			fence := "```"
			if strings.HasPrefix(trimmed, "~~~") {
				fence = "~~~"
			}
			lang := strings.TrimSpace(m[1])
			if lang == "" {
				lang = "code"
			}
			i++
			var codeLines []string
			for i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence) {
				codeLines = append(codeLines, lines[i])
				i++
			}
			if i < len(lines) {
				i++
			}
			blocks = append(blocks, typesetBlock{
				ID:    nextID(),
				Kind:  tbCode,
				Lang:  lang,
				Lines: codeLines,
			})
			continue
		}

		// 2. GFM Table
		if strings.Contains(raw, "|") && i+1 < len(lines) && tsTableSepRe.MatchString(lines[i+1]) {
			headers := splitTypesetTableRow(raw)
			i += 2
			var rows [][]string
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" && strings.Contains(lines[i], "|") {
				rows = append(rows, splitTypesetTableRow(lines[i]))
				i++
			}
			blocks = append(blocks, typesetBlock{
				ID:      nextID(),
				Kind:    tbTable,
				Headers: headers,
				Rows:    rows,
			})
			continue
		}

		// 3. Heading
		if m := tsHeadingRe.FindStringSubmatch(trimmed); m != nil {
			blocks = append(blocks, typesetBlock{
				ID:    nextID(),
				Kind:  tbHeading,
				Level: len(m[1]),
				Text:  strings.TrimSpace(m[2]),
			})
			i++
			continue
		}

		// 4. Horizontal Rule
		if tsHRRe.MatchString(trimmed) {
			blocks = append(blocks, typesetBlock{ID: nextID(), Kind: tbHR})
			i++
			continue
		}

		// 5. Standalone Obsidian / Markdown Image
		if m := tsImgWikiRe.FindStringSubmatch(trimmed); m != nil {
			target := strings.TrimSpace(m[1])
			alias := strings.TrimSpace(m[2])
			if tsImgExtRe.MatchString(target) || strings.HasPrefix(target, "{{IMG_") {
				if isDigits(alias) {
					alias = ""
				}
				blocks = append(blocks, typesetBlock{
					ID:     nextID(),
					Kind:   tbImage,
					ImgSrc: target,
					ImgAlt: alias,
				})
				i++
				continue
			}
		}
		if m := tsImgMdRe.FindStringSubmatch(trimmed); m != nil {
			href := cleanTypesetMdHref(m[2])
			if href != "" {
				blocks = append(blocks, typesetBlock{
					ID:     nextID(),
					Kind:   tbImage,
					ImgSrc: href,
					ImgAlt: strings.TrimSpace(m[1]),
				})
				i++
				continue
			}
		}

		// 6. Blockquote / Obsidian Callout
		if tsQuoteLineRe.MatchString(trimmed) {
			var qLines []string
			for i < len(lines) {
				if m := tsQuoteLineRe.FindStringSubmatch(lines[i]); m != nil {
					qLines = append(qLines, m[1])
					i++
				} else {
					break
				}
			}
			if len(qLines) > 0 {
				if cm := tsCalloutHeadRe.FindStringSubmatch(strings.TrimSpace(qLines[0])); cm != nil {
					var bodyLines []string
					for _, l := range qLines[1:] {
						if strings.TrimSpace(l) != "" {
							bodyLines = append(bodyLines, strings.TrimSpace(l))
						}
					}
					blocks = append(blocks, typesetBlock{
						ID:           nextID(),
						Kind:         tbCallout,
						CalloutKind:  strings.ToLower(cm[1]),
						CalloutTitle: strings.TrimSpace(cm[2]),
						Lines:        bodyLines,
					})
					continue
				}
			}
			var cleanQ []string
			for _, l := range qLines {
				if strings.TrimSpace(l) != "" {
					cleanQ = append(cleanQ, strings.TrimSpace(l))
				}
			}
			blocks = append(blocks, typesetBlock{
				ID:    nextID(),
				Kind:  tbQuote,
				Lines: cleanQ,
			})
			continue
		}

		// 7. Lists
		if tsListLineRe.MatchString(trimmed) {
			ordered := regexp.MustCompile(`^\d+\.\s+`).MatchString(trimmed)
			var items []typesetListItem
			for i < len(lines) {
				if m := tsListLineRe.FindStringSubmatch(lines[i]); m != nil {
					itemTxt := strings.TrimSpace(m[1])
					if tm := tsTaskItemRe.FindStringSubmatch(itemTxt); tm != nil {
						items = append(items, typesetListItem{
							Text:    strings.TrimSpace(tm[2]),
							IsTask:  true,
							Checked: strings.ToLower(tm[1]) == "x",
						})
					} else {
						items = append(items, typesetListItem{Text: itemTxt})
					}
					i++
				} else {
					break
				}
			}
			blocks = append(blocks, typesetBlock{
				ID:      nextID(),
				Kind:    tbList,
				Ordered: ordered,
				Items:   items,
			})
			continue
		}

		// 8. Normal paragraph
		pLines := []string{trimmed}
		i++
		for i < len(lines) {
			nxt := strings.TrimSpace(lines[i])
			if nxt == "" ||
				tsHeadingRe.MatchString(nxt) ||
				tsFenceRe.MatchString(nxt) ||
				tsHRRe.MatchString(nxt) ||
				tsQuoteLineRe.MatchString(nxt) ||
				tsListLineRe.MatchString(nxt) ||
				tsImgMdRe.MatchString(nxt) ||
				tsImgWikiRe.MatchString(nxt) ||
				(strings.Contains(lines[i], "|") && i+1 < len(lines) && tsTableSepRe.MatchString(lines[i+1])) {
				break
			}
			pLines = append(pLines, nxt)
			i++
		}
		blocks = append(blocks, typesetBlock{
			ID:   nextID(),
			Kind: tbParagraph,
			Text: strings.Join(pLines, " "),
		})
	}
	return blocks
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

func buildTypesetBlueprintSkeleton(blocks []typesetBlock) string {
	var sb strings.Builder
	for idx, b := range blocks {
		if idx >= 120 {
			sb.WriteString(fmt.Sprintf("...（其余 %d 个区块略）\n", len(blocks)-idx))
			break
		}
		switch b.Kind {
		case tbHeading:
			sb.WriteString(fmt.Sprintf("[%s] H%d: %s\n", b.ID, b.Level, truncateRunes(b.Text, 80)))
		case tbParagraph:
			sb.WriteString(fmt.Sprintf("[%s] p(%d字): %s\n", b.ID, len([]rune(b.Text)), truncateRunes(b.Text, 95)))
		case tbImage:
			sb.WriteString(fmt.Sprintf("[%s] image(%s): %s\n", b.ID, b.ImgSrc, truncateRunes(b.ImgAlt, 40)))
		case tbQuote:
			sb.WriteString(fmt.Sprintf("[%s] quote: %s\n", b.ID, truncateRunes(strings.Join(b.Lines, " "), 95)))
		case tbCallout:
			sb.WriteString(fmt.Sprintf("[%s] callout(%s): %s\n", b.ID, b.CalloutKind, truncateRunes(b.CalloutTitle+" "+strings.Join(b.Lines, " "), 90)))
		case tbList:
			var sample []string
			for j, it := range b.Items {
				if j >= 3 {
					break
				}
				sample = append(sample, truncateRunes(it.Text, 28))
			}
			sb.WriteString(fmt.Sprintf("[%s] list(%d项): %s\n", b.ID, len(b.Items), strings.Join(sample, " | ")))
		case tbTable:
			sb.WriteString(fmt.Sprintf("[%s] table(%d列×%d行): %s\n", b.ID, len(b.Headers), len(b.Rows), strings.Join(b.Headers, " | ")))
		case tbCode:
			sb.WriteString(fmt.Sprintf("[%s] code(%s, %d行)\n", b.ID, b.Lang, len(b.Lines)))
		case tbHR:
			sb.WriteString(fmt.Sprintf("[%s] hr\n", b.ID))
		}
	}
	return strings.TrimSpace(sb.String())
}

func sanitizeInlineStyleAttr(raw, fallback string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback
	}
	// If the LLM returned an HTML tag wrapper like `<p style="...">{{content}}</p>`,
	// extract the inner style attribute rather than breaking the outer attribute quote.
	if strings.Contains(s, "<") {
		if m := tsStyleAttrRe.FindStringSubmatch(s); len(m) == 3 {
			s = firstStr(strings.TrimSpace(m[1]), strings.TrimSpace(m[2]))
		} else {
			return fallback
		}
	}
	s = strings.NewReplacer(`"`, "", `<`, "", `>`, "", "\n", " ", "\r", " ").Replace(s)
	low := strings.ToLower(s)
	if strings.Contains(low, "javascript:") || strings.Contains(low, "expression(") {
		return fallback
	}
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// fillTemplateSlots injects textVal and numVal ONLY into text-node content
// placeholders outside HTML tag attributes, so theme tokens like color:{{TEXT}};
// inside style="..." are NEVER corrupted by body content (#514).
func fillTemplateSlots(tpl, textVal, numVal string) string {
	out := tpl
	if numVal != "" {
		out = tsNumSlotRe.ReplaceAllStringFunc(out, func(string) string { return numVal })
	}
	return tsTagOrSlotRe.ReplaceAllStringFunc(out, func(tok string) string {
		if strings.HasPrefix(tok, "<") {
			return tok
		}
		return textVal
	})
}

// hasContentSlotOutsideTag reports whether tpl contains a content placeholder
// in HTML text-node position (outside `<...>` tag attributes).
func hasContentSlotOutsideTag(tpl string) bool {
	found := false
	for _, tok := range tsTagOrSlotRe.FindAllString(tpl, -1) {
		if !strings.HasPrefix(tok, "<") {
			found = true
			break
		}
	}
	return found
}

func renderTypesetInlineHTML(rawText, strongStyle string) string {
	type markEntry struct {
		bg    string
		inner string
	}
	var marks []markEntry
	s := tsMarkSpanRe.ReplaceAllStringFunc(rawText, func(m string) string {
		sub := tsMarkSpanRe.FindStringSubmatch(m)
		if len(sub) != 3 {
			return m
		}
		bg := regexp.MustCompile(`[^#a-zA-Z0-9(),.\s%-]`).ReplaceAllString(sub[1], "")
		idx := len(marks)
		marks = append(marks, markEntry{bg: bg, inner: sub[2]})
		return fmt.Sprintf("@@TSMARK_%d@@", idx)
	})

	s = tsObsidianCmtRe.ReplaceAllString(s, "")

	type inlinePlaceholder struct {
		html string
	}
	var inlineImgs []inlinePlaceholder
	s = tsImgInlineRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := tsImgInlineRe.FindStringSubmatch(m)
		if len(sub) != 3 {
			return m
		}
		alt := html.EscapeString(strings.TrimSpace(sub[1]))
		src := html.EscapeString(strings.TrimSpace(sub[2]))
		idx := len(inlineImgs)
		inlineImgs = append(inlineImgs, inlinePlaceholder{
			html: fmt.Sprintf(`<img src="%s" alt="%s" style="display:block;max-width:100%%;height:auto;margin:10px auto;border-radius:{{IMG_RADIUS}};box-shadow:{{IMG_SHADOW}};" />`, src, alt),
		})
		return fmt.Sprintf("@@TSIMG_%d@@", idx)
	})

	s = html.EscapeString(s)

	// [[target|alias]] -> alias/target label
	s = tsWikiLinkRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := tsWikiLinkRe.FindStringSubmatch(m)
		if len(sub) != 2 {
			return m
		}
		parts := strings.SplitN(sub[1], "|", 2)
		lbl := strings.TrimSpace(parts[0])
		if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			lbl = strings.TrimSpace(parts[1])
		}
		return lbl
	})

	// [label](url)
	s = tsExtLinkRe.ReplaceAllString(s, `<a href="$2" style="color:{{ACCENT}};text-decoration:underline;">$1</a>`)

	// `code`
	s = tsInlineCodeRe.ReplaceAllString(s, `<code style="font-family:Menlo,Consolas,monospace;font-size:0.88em;background:{{QUOTE_BG}};color:{{ACCENT}};padding:2px 5px;border-radius:4px;">$1</code>`)

	// ==highlight==
	s = tsHighlightRe.ReplaceAllString(s, `<mark style="background:#fff1a6;color:#222;padding:1px 4px;border-radius:3px;">$1</mark>`)

	// **bold**
	effStrong := sanitizeInlineStyleAttr(strongStyle, "font-weight:700;color:{{TEXT}};")
	s = tsBoldRe.ReplaceAllString(s, `<strong style="`+effStrong+`">$1</strong>`)

	// ~~strike~~
	s = tsStrikeRe.ReplaceAllString(s, `<del style="color:{{MUTED}};">$1</del>`)

	// *italic*
	s = tsItalicRe.ReplaceAllString(s, `<em style="font-style:italic;">$1</em>`)

	for idx, mk := range marks {
		tok := fmt.Sprintf("@@TSMARK_%d@@", idx)
		repl := fmt.Sprintf(`<mark style="background:%s;color:#222;padding:1px 4px;border-radius:3px;">%s</mark>`, mk.bg, html.EscapeString(mk.inner))
		s = strings.ReplaceAll(s, tok, repl)
	}
	for idx, im := range inlineImgs {
		s = strings.ReplaceAll(s, fmt.Sprintf("@@TSIMG_%d@@", idx), im.html)
	}
	return s
}

func compileTypesetBlueprintHTML(title string, blocks []typesetBlock, bp articleTypesetBlueprint) string {
	sectionStyle := sanitizeInlineStyleAttr(
		bp.SectionStyle,
		"font-family:{{FONT_FAMILY}};font-size:{{FONT_SIZE}};line-height:{{LINE_HEIGHT}};color:{{TEXT}};background:{{BG}};padding:22px 20px 28px;letter-spacing:0.02em;word-break:break-word;box-sizing:border-box;",
	)
	pStyle := sanitizeInlineStyleAttr(bp.PStyle, "margin:12px 0;color:{{TEXT}};line-height:{{LINE_HEIGHT}};")
	strongStyle := sanitizeInlineStyleAttr(bp.StrongStyle, "font-weight:700;color:{{TEXT}};")

	h2Tpl := sanitizeWechatTypesetHTML(bp.H2Template)
	if !hasContentSlotOutsideTag(h2Tpl) {
		h2Tpl = `<h2 style="margin:24px 0 12px;font-size:17.5px;font-weight:700;line-height:1.4;color:{{TEXT}};padding-left:11px;border-left:4px solid {{ACCENT}};">{{BODY}}</h2>`
	}
	h3Tpl := sanitizeWechatTypesetHTML(bp.H3Template)
	if !hasContentSlotOutsideTag(h3Tpl) {
		h3Tpl = `<h3 style="margin:18px 0 8px;font-size:16px;font-weight:700;line-height:1.45;color:{{ACCENT}};">{{BODY}}</h3>`
	}
	quoteTpl := sanitizeWechatTypesetHTML(bp.QuoteTemplate)
	if !hasContentSlotOutsideTag(quoteTpl) {
		quoteTpl = `<blockquote style="margin:16px 0;padding:12px 16px;border-left:4px solid {{ACCENT}};background:{{QUOTE_BG}};border-radius:0 8px 8px 0;color:{{TEXT}};">{{BODY}}</blockquote>`
	}
	listItemTpl := sanitizeWechatTypesetHTML(bp.ListItemTemplate)
	dividerHTML := sanitizeWechatTypesetHTML(bp.DividerHTML)
	if dividerHTML == "" {
		dividerHTML = `<hr style="border:0;border-top:1px solid {{BORDER}};margin:22px 0;" />`
	}
	leadCardHTML := sanitizeWechatTypesetHTML(bp.LeadCardHTML)
	if hasContentSlotOutsideTag(leadCardHTML) || tsBodyOnlySlotRe.MatchString(leadCardHTML) {
		leadCardHTML = ""
	}
	endingCardHTML := sanitizeWechatTypesetHTML(bp.EndingCardHTML)
	if hasContentSlotOutsideTag(endingCardHTML) || tsBodyOnlySlotRe.MatchString(endingCardHTML) {
		endingCardHTML = ""
	}

	highlightSet := map[string]bool{}
	for _, id := range bp.HighlightBlocks {
		highlightSet[strings.ToUpper(strings.TrimSpace(id))] = true
	}
	stepListSet := map[string]bool{}
	for _, id := range bp.StepListBlocks {
		stepListSet[strings.ToUpper(strings.TrimSpace(id))] = true
	}

	calloutPalette := map[string][3]string{
		"note":      {"📝", "说明", "#3b6ea5"},
		"info":      {"ℹ️", "信息", "#3b6ea5"},
		"tip":       {"💡", "提示", "#2f7d57"},
		"hint":      {"💡", "提示", "#2f7d57"},
		"important": {"📌", "重要", "#6b4e9b"},
		"warning":   {"⚠️", "注意", "#b45309"},
		"caution":   {"🚨", "警示", "#b91c1c"},
		"danger":    {"🚨", "危险", "#b91c1c"},
		"quote":     {"❝", "引用", "#64748b"},
	}

	var out []string
	h2Count := 0
	leadInserted := false
	cleanTitle := strings.TrimSpace(title)

	renderFigure := func(src, alt string) string {
		capHTML := ""
		if strings.TrimSpace(alt) != "" {
			capHTML = fmt.Sprintf(`<figcaption style="margin-top:6px;text-align:center;font-size:12.5px;color:{{MUTED}};">%s</figcaption>`, html.EscapeString(alt))
		}
		return fmt.Sprintf(`<figure style="margin:16px 0;padding:0;text-align:center;"><img src="%s" alt="%s" style="display:block;max-width:100%%;height:auto;margin:0 auto;border-radius:{{IMG_RADIUS}};box-shadow:{{IMG_SHADOW}};" />%s</figure>`, html.EscapeString(src), html.EscapeString(alt), capHTML)
	}

	for idx, b := range blocks {
		// Skip duplicate leading H1 matching article title (WeChat renders title separately).
		if idx == 0 && b.Kind == tbHeading && b.Level == 1 && cleanTitle != "" && strings.EqualFold(strings.TrimSpace(b.Text), cleanTitle) {
			continue
		}

		if leadCardHTML != "" && !leadInserted && b.Kind == tbHeading && h2Count == 0 {
			out = append(out, leadCardHTML)
			leadInserted = true
		}

		// Optional bespoke block HTML from AI, always guaranteeing {{IMG_N}} survival.
		if rawCustom := strings.TrimSpace(bp.CustomBlocks[b.ID]); rawCustom != "" {
			customClean := sanitizeWechatTypesetHTML(rawCustom)
			if customClean != "" {
				out = append(out, customClean)
				for _, tok := range tsImgTokenRe.FindAllString(b.Text, -1) {
					if !strings.Contains(customClean, tok) {
						out = append(out, renderFigure(tok, ""))
					}
				}
				if b.Kind == tbImage && !strings.Contains(customClean, b.ImgSrc) {
					out = append(out, renderFigure(b.ImgSrc, b.ImgAlt))
				}
				continue
			}
		}

		switch b.Kind {
		case tbHeading:
			inner := renderTypesetInlineHTML(b.Text, strongStyle)
			if b.Level == 1 {
				out = append(out, fmt.Sprintf(`<h1 style="margin:24px 0 14px;font-size:21px;font-weight:700;line-height:1.4;color:{{TEXT}};padding-bottom:8px;border-bottom:1.5px solid {{BORDER}};">%s</h1>`, inner))
			} else if b.Level == 2 {
				h2Count++
				if bp.InsertDividerBeforeH2 && h2Count > 1 {
					out = append(out, dividerHTML)
				}
				numStr := fmt.Sprintf("%02d", h2Count)
				out = append(out, fillTemplateSlots(h2Tpl, inner, numStr))
			} else if b.Level == 3 {
				out = append(out, fillTemplateSlots(h3Tpl, inner, ""))
			} else {
				out = append(out, fmt.Sprintf(`<h4 style="margin:14px 0 6px;font-size:15px;font-weight:700;line-height:1.5;color:{{TEXT}};">%s</h4>`, inner))
			}

		case tbHR:
			out = append(out, dividerHTML)

		case tbImage:
			out = append(out, renderFigure(b.ImgSrc, b.ImgAlt))

		case tbCode:
			lang := html.EscapeString(b.Lang)
			codeBody := html.EscapeString(strings.Join(b.Lines, "\n"))
			out = append(out,
				`<section style="margin:16px 0;border-radius:8px;overflow:hidden;background:{{CODE_BG}};border:1px solid {{BORDER}};">`+
					`<section style="padding:7px 12px;background:rgba(255,255,255,0.06);display:flex;align-items:center;justify-content:space-between;">`+
					`<span style="font-size:11px;letter-spacing:2px;"><span style="display:inline-block;width:9px;height:9px;border-radius:50%;background:#ff5f56;margin-right:5px;"></span><span style="display:inline-block;width:9px;height:9px;border-radius:50%;background:#ffbd2e;margin-right:5px;"></span><span style="display:inline-block;width:9px;height:9px;border-radius:50%;background:#27c93f;"></span></span>`+
					`<span style="font-family:Menlo,Consolas,monospace;font-size:11px;color:rgba(255,255,255,0.55);">`+lang+`</span>`+
					`</section>`+
					`<pre style="margin:0;padding:12px 14px;overflow-x:auto;font-family:Menlo,Consolas,monospace;font-size:12.5px;line-height:1.6;color:{{CODE_TEXT}};white-space:pre;"><code>`+codeBody+`</code></pre>`+
					`</section>`,
			)

		case tbTable:
			var ths strings.Builder
			for _, h := range b.Headers {
				ths.WriteString(fmt.Sprintf(`<th style="padding:8px 10px;border:1px solid {{BORDER}};background:{{TABLE_HEAD_BG}};color:{{TEXT}};font-weight:700;text-align:left;">%s</th>`, renderTypesetInlineHTML(h, strongStyle)))
			}
			var trs strings.Builder
			for rIdx, row := range b.Rows {
				bgTok := "{{BG}}"
				if rIdx%2 == 1 {
					bgTok = "{{QUOTE_BG}}"
				}
				trs.WriteString("<tr>")
				for cIdx := range b.Headers {
					cell := ""
					if cIdx < len(row) {
						cell = row[cIdx]
					}
					trs.WriteString(fmt.Sprintf(`<td style="padding:8px 10px;border:1px solid {{BORDER}};background:%s;color:{{TEXT}};vertical-align:top;">%s</td>`, bgTok, renderTypesetInlineHTML(cell, strongStyle)))
				}
				trs.WriteString("</tr>")
			}
			out = append(out, fmt.Sprintf(`<section style="margin:16px 0;overflow-x:auto;"><table style="width:100%%;border-collapse:collapse;font-size:13.5px;line-height:1.55;"><thead><tr>%s</tr></thead><tbody>%s</tbody></table></section>`, ths.String(), trs.String()))

		case tbCallout:
			meta, ok := calloutPalette[b.CalloutKind]
			if !ok {
				meta = calloutPalette["note"]
			}
			ct := b.CalloutTitle
			if ct == "" {
				ct = meta[1]
			}
			var body strings.Builder
			for _, l := range b.Lines {
				body.WriteString(fmt.Sprintf(`<p style="margin:6px 0 0;color:{{TEXT}};">%s</p>`, renderTypesetInlineHTML(l, strongStyle)))
			}
			out = append(out, fmt.Sprintf(`<section style="margin:16px 0;padding:12px 14px;border-radius:8px;border-left:4px solid %s;background:{{QUOTE_BG}};"><p style="margin:0;font-weight:700;color:%s;font-size:14.5px;">%s %s</p>%s</section>`, meta[2], meta[2], meta[0], html.EscapeString(ct), body.String()))

		case tbQuote:
			var qParts []string
			for _, l := range b.Lines {
				qParts = append(qParts, fmt.Sprintf(`<p style="margin:4px 0;color:{{TEXT}};">%s</p>`, renderTypesetInlineHTML(l, strongStyle)))
			}
			out = append(out, fillTemplateSlots(quoteTpl, strings.Join(qParts, ""), ""))

		case tbList:
			useCardList := (stepListSet[b.ID] || len(b.Items) <= 6) && hasContentSlotOutsideTag(listItemTpl)
			if useCardList {
				var itemsHTML strings.Builder
				itemsHTML.WriteString(`<section style="margin:14px 0;">`)
				for idx, it := range b.Items {
					numLbl := fmt.Sprintf("%02d", idx+1)
					if !b.Ordered {
						numLbl = "•"
						if stepListSet[b.ID] {
							numLbl = fmt.Sprintf("%02d", idx+1)
						}
					}
					if it.IsTask {
						if it.Checked {
							numLbl = "☑"
						} else {
							numLbl = "☐"
						}
					}
					txt := renderTypesetInlineHTML(it.Text, strongStyle)
					itemsHTML.WriteString(fillTemplateSlots(listItemTpl, txt, numLbl))
				}
				itemsHTML.WriteString(`</section>`)
				out = append(out, itemsHTML.String())
			} else {
				tag := "ul"
				if b.Ordered {
					tag = "ol"
				}
				var lis strings.Builder
				for _, it := range b.Items {
					txt := renderTypesetInlineHTML(it.Text, strongStyle)
					if it.IsTask {
						mark := "☐"
						st := "color:{{TEXT}};"
						if it.Checked {
							mark = "☑"
							st = "color:{{MUTED}};text-decoration:line-through;"
						}
						lis.WriteString(fmt.Sprintf(`<li style="margin:6px 0;list-style:none;margin-left:-18px;%s"><span style="color:{{ACCENT}};margin-right:6px;">%s</span>%s</li>`, st, mark, txt))
					} else {
						lis.WriteString(fmt.Sprintf(`<li style="margin:6px 0;color:{{TEXT}};">%s</li>`, txt))
					}
				}
				out = append(out, fmt.Sprintf(`<%s style="margin:12px 0;padding-left:22px;">%s</%s>`, tag, lis.String(), tag))
			}

		case tbParagraph:
			inner := renderTypesetInlineHTML(b.Text, strongStyle)
			if highlightSet[b.ID] {
				out = append(out, fillTemplateSlots(quoteTpl, fmt.Sprintf(`<p style="margin:0;color:{{TEXT}};line-height:{{LINE_HEIGHT}};">%s</p>`, inner), ""))
			} else {
				out = append(out, fmt.Sprintf(`<p style="%s">%s</p>`, pStyle, inner))
			}
		}

		if leadCardHTML != "" && !leadInserted && idx >= 1 {
			out = append(out, leadCardHTML)
			leadInserted = true
		}
	}

	if leadCardHTML != "" && !leadInserted {
		out = append([]string{leadCardHTML}, out...)
	}
	if endingCardHTML != "" {
		out = append(out, endingCardHTML)
	}

	return fmt.Sprintf(`<section style="%s">%s</section>`, sectionStyle, strings.Join(out, "\n"))
}

func parseTypesetBlueprintOutput(raw string) (bp *articleTypesetBlueprint, themeName, summary string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, "", "", false
	}
	candidate := stripJSONCandidate(trimmed)
	var parsed struct {
		ThemeName string                   `json:"themeName"`
		Summary   string                   `json:"summary"`
		Blueprint *articleTypesetBlueprint `json:"blueprint"`
	}
	if json.Unmarshal([]byte(candidate), &parsed) != nil || parsed.Blueprint == nil {
		return nil, "", "", false
	}
	b := parsed.Blueprint
	if strings.TrimSpace(b.H2Template) == "" &&
		strings.TrimSpace(b.QuoteTemplate) == "" &&
		strings.TrimSpace(b.PStyle) == "" &&
		strings.TrimSpace(b.LeadCardHTML) == "" &&
		strings.TrimSpace(b.ListItemTemplate) == "" {
		return nil, "", "", false
	}
	return b,
		firstStr(strings.TrimSpace(parsed.ThemeName), "AI 定制版式"),
		firstStr(strings.TrimSpace(parsed.Summary), "已完成 AI 版式蓝图设计与高速渲染"),
		true
}
