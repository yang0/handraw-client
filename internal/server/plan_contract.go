package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Translate planning responses into the client's editable card contract.
// The website uses subject/cover/illustrations; local text providers may use
// theme/slots. Keep that difference out of the form and generation code.
func seriesCards(raw json.RawMessage) []map[string]string {
	var obj struct {
		Items []map[string]any `json:"items"`
		Cards []map[string]any `json:"cards"`
	}
	var rows []map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		rows = obj.Items
		if len(rows) == 0 {
			rows = obj.Cards
		}
	} else {
		_ = json.Unmarshal(raw, &rows)
	}
	var out []map[string]string
	for i, row := range rows {
		theme := firstStr(planPreserveString(row, "theme"), planPreserveString(row, "subject"), planPreserveString(row, "prompt"))
		if theme == "" {
			continue
		}
		out = append(out, map[string]string{
			"theme": theme, "title": firstStr(planString(row, "title"), fmt.Sprintf("第 %d 张", i+1)),
			"text": planPreserveString(row, "text"), "layout": normalizePlanLayoutID(planString(row, "layout")),
		})
	}
	return out
}

func planString(row map[string]any, key string) string {
	v, _ := row[key].(string)
	return strings.TrimSpace(v)
}

func planPreserveString(row map[string]any, key string) string {
	v, _ := row[key].(string)
	return trimOuterBlankLines(v)
}

func normalizePlanLayoutID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.IndexAny(s, ":：(（ \t\n\r"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func planningSource(raw json.RawMessage) string {
	var response struct{ Source string }
	_ = json.Unmarshal(raw, &response)
	if response.Source == "template" || response.Source == "local" {
		return "local"
	}
	return "site"
}

func articleBlocks(content string) []map[string]any {
	var blocks []map[string]any
	for _, line := range strings.Split(content, "\n") {
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		kind := "p"
		if strings.HasPrefix(text, "#") {
			level := len(text) - len(strings.TrimLeft(text, "#"))
			if level > 6 {
				level = 6
			}
			kind = fmt.Sprintf("h%d", level)
		}
		blocks = append(blocks, map[string]any{"idx": len(blocks), "kind": kind, "text": text})
	}
	return blocks
}

func stripMarkdownLead(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#>*+-` \t")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	return strings.TrimSpace(s)
}

func snapAnchorToContent(anchor, content string, blocks []map[string]any) string {
	anchor = strings.TrimSpace(anchor)
	if anchor != "" && strings.Contains(content, anchor) {
		return anchor
	}
	if anchor != "" {
		clean := stripMarkdownLead(anchor)
		if clean != "" && strings.Contains(content, clean) {
			return clean
		}
		// Match against article blocks by normalized containment or prefix overlap.
		for _, blk := range blocks {
			txt, _ := blk["text"].(string)
			if txt == "" {
				continue
			}
			cleanBlk := stripMarkdownLead(txt)
			if clean != "" && (strings.Contains(cleanBlk, clean) || strings.Contains(clean, cleanBlk)) {
				return txt
			}
		}
		// Try matching the first 12 runes of cleaned anchor.
		prefix := firstNRunes(clean, 12)
		if utf8.RuneCountInString(prefix) >= 4 {
			for _, blk := range blocks {
				txt, _ := blk["text"].(string)
				if strings.Contains(txt, prefix) {
					return txt
				}
			}
		}
	}
	return anchor
}

func normalizeArticlePlanScope(planScope string, includeCover bool) (scope string, wantCover bool, wantInline bool) {
	switch strings.ToLower(strings.TrimSpace(planScope)) {
	case "cover", "cover_only":
		return "cover", true, false
	case "inline", "inline_only", "illustrations":
		return "inline", false, true
	case "both", "all":
		return "both", true, true
	default:
		if includeCover {
			return "both", true, true
		}
		return "inline", false, true
	}
}

func resolveArticleTitle(title, content string) string {
	t := strings.TrimSpace(title)
	if t != "" && t != "未命名" && t != "（未命名）" && t != "未命名文章" {
		return stripMarkdownLead(t)
	}
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			h := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			if h != "" {
				return stripMarkdownLead(h)
			}
		}
	}
	return stripMarkdownLead(t)
}

func hasCJKRune(s string) bool {
	for _, r := range s {
		if r >= 0x3400 && r <= 0x9FFF {
			return true
		}
	}
	return false
}

func articleIsChinese(title, content string) bool {
	if hasCJKRune(title) {
		return true
	}
	return hasCJKRune(firstNRunes(content, 400))
}

// enrichCoverSlotTheme ensures cover prompts include an explicit main title and
// (for Chinese articles) a Simplified Chinese visible-text requirement so image
// models do not omit the headline or hallucinate English text (#278).
func enrichCoverSlotTheme(theme, articleTitle, content string) string {
	out := strings.TrimSpace(theme)
	if out == "" {
		return ""
	}
	cleanTitle := firstNRunes(resolveArticleTitle(articleTitle, content), 28)
	if articleIsChinese(articleTitle, content) {
		hasTitle := strings.Contains(out, "主标题") || strings.Contains(out, "封面标题") || strings.Contains(out, "大标题")
		if !hasTitle && cleanTitle != "" && strings.Contains(out, cleanTitle) {
			hasTitle = true
		}
		if !hasTitle && cleanTitle != "" {
			out = fmt.Sprintf("封面主标题：「%s」。%s", cleanTitle, out)
		}
		hasZhRule := strings.Contains(out, "简体中文") || strings.Contains(out, "中文文字") || strings.Contains(out, "禁止英文") || strings.Contains(out, "严禁出现英文") || strings.Contains(out, "不要英文")
		if !hasZhRule {
			if !strings.HasSuffix(out, "。") && !strings.HasSuffix(out, ".") {
				out += "。"
			}
			out += "画面中主标题及全部可见文字必须使用清晰准确的简体中文排版，主标题醒目突出并留出清晰文字区，严禁擅自翻译成英文或出现任何英文装饰字。"
		}
		return out
	}
	if cleanTitle != "" {
		low := strings.ToLower(out)
		if !strings.Contains(low, "title") && !strings.Contains(low, strings.ToLower(cleanTitle)) {
			out = fmt.Sprintf("Cover main title: \"%s\". %s", cleanTitle, out)
		}
	}
	return out
}

func articleSlots(raw json.RawMessage, content, coverRatio, inlineRatio string, includeCover bool) ([]map[string]any, []string) {
	scope, _, _ := normalizeArticlePlanScope("", includeCover)
	return articleSlotsWithScope(raw, "", content, coverRatio, inlineRatio, scope)
}

func articleSlotsWithScope(raw json.RawMessage, title, content, coverRatio, inlineRatio, planScope string) ([]map[string]any, []string) {
	_, wantCover, wantInline := normalizeArticlePlanScope(planScope, true)
	var obj struct {
		Cover             map[string]any   `json:"cover"`
		Illustrations     []map[string]any `json:"illustrations"`
		Slots             []map[string]any `json:"slots"`
		RecommendedStyles []string         `json:"recommendedStyles"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return nil, nil
	}
	rows := obj.Slots
	if len(rows) == 0 {
		if wantCover && obj.Cover != nil {
			obj.Cover["role"] = "cover"
			rows = append(rows, obj.Cover)
		}
		if wantInline {
			rows = append(rows, obj.Illustrations...)
		}
	}
	blocks := articleBlocks(content)
	var slots []map[string]any
	coverCount := 0
	for _, row := range rows {
		role := firstStr(planString(row, "role"), "inline")
		if role != "cover" {
			role = "inline"
		}
		if role == "cover" {
			if !wantCover || coverCount >= 1 {
				continue
			}
		} else if !wantInline {
			continue
		}
		theme := firstStr(planString(row, "theme"), planString(row, "subject"))
		if theme == "" {
			continue
		}
		ratio := inlineRatio
		if role == "cover" {
			ratio = coverRatio
			theme = enrichCoverSlotTheme(theme, title, content)
			coverCount++
		}
		anchor := firstStr(planString(row, "anchor"), planString(row, "anchorText"))
		if role == "cover" {
			anchor = ""
		} else {
			if anchor == "" {
				if index, ok := row["afterBlockIdx"].(float64); ok && int(index) >= 0 && int(index) < len(blocks) {
					anchor, _ = blocks[int(index)]["text"].(string)
				}
			}
			anchor = snapAnchorToContent(anchor, content, blocks)
		}
		slotLayout := ""
		if role != "cover" {
			slotLayout = normalizePlanLayoutID(planString(row, "layout"))
		}
		slots = append(slots, map[string]any{
			"role": role, "theme": theme, "anchor": anchor, "ratio": ratio,
			"title":  firstStr(planString(row, "title"), planString(row, "purpose"), fmt.Sprintf("配图 %d", len(slots)+1)),
			"layout": slotLayout,
		})
	}
	return slots, obj.RecommendedStyles
}

func articlePlanRequest(title, content, style, coverRatio, inlineRatio, planScope string) map[string]any {
	scope, wantCover, _ := normalizeArticlePlanScope(planScope, true)
	return map[string]any{
		"title": title, "blocks": articleBlocks(content), "charCount": utf8.RuneCountInString(content),
		"styleId": style, "coverRatio": coverRatio, "inlineRatio": inlineRatio,
		"includeCover": wantCover, "planScope": scope,
	}
}
