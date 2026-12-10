package server

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/yang0/handraw-client/internal/store"
)

var (
	pvURLRe          = regexp.MustCompile(`(?i)https?://\S+`)
	pvMentionLineRe  = regexp.MustCompile(`^\s*@[A-Za-z0-9_.-]{2,}`)
	pvMentionTokenRe = regexp.MustCompile(`@[A-Za-z0-9_.-]{2,}`)
	pvHashtagRe      = regexp.MustCompile(`#[^\s#]+`)
	pvWorkTagBlockRe = regexp.MustCompile(`【\s*(?:画风|图型)[：:][^】]*】`)
)

var pvWorkPlaceholders = map[string]bool{
	"手绘风创作":      true,
	"手绘创作":       true,
	"未命名作品":      true,
	"未命名":        true,
	"无标题":        true,
	"生成作品":       true,
	"skill 手绘创作": true,
	"直出创作":       true,
	"手绘文章配图":     true,
	"生图":         true,
	"生成图片":       true,
	"云端生图":       true,
	"生图结果":       true,
	"图片展示":       true,
	"作品展示":       true,
}

var pvInspBoilerplate = []string{
	"查看 handraw 社区精选",
	"handraw 手绘风创作社区",
	"点击查看原文",
	"扫码关注",
	"登录后查看",
	"收藏到 ",
}

var pvInspExactJunk = map[string]bool{
	"手绘风创作":      true,
	"手绘创作":       true,
	"未命名作品":      true,
	"未命名":        true,
	"无标题":        true,
	"生成作品":       true,
	"skill 手绘创作": true,
	"直出创作":       true,
	"手绘文章配图":     true,
	"生图":         true,
	"生成图片":       true,
	"云端生图":       true,
	"生图结果":       true,
	"图片展示":       true,
	"作品展示":       true,
	"收藏":         true,
	"求提示词":       true,
	"帮我生成三视图":    true,
	"好在哪里":       true,
	"是的呢":        true,
	"谢谢":         true,
	"感谢":         true,
	"thanks":     true,
	"thank you":  true,
	"nice":       true,
	"cool":       true,
	"awesome":    true,
}

var pvVisualCueWords = []string{
	"风格", "画风", "构图", "视角", "光影", "色调", "配色", "背景", "特写", "景别",
	"插画", "水彩", "摄影", "写实", "卡通", "3d", "海报", "封面", "线条", "质感",
	"人物", "少女", "猫咪", "风景", "建筑", "镜头", "留白", "国风", "像素", "漫画",
	"style", "portrait", "illustration", "lighting", "background", "camera", "shot",
	"watercolor", "cinematic", "minimalist", "poster", "sketch", "render", "anime",
	"pastel", "vintage", "aesthetic", "scene", "character", "composition",
}

func pvHasCJK(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}

func pvStripCore(text string) string {
	s := pvURLRe.ReplaceAllString(text, " ")
	s = pvWorkTagBlockRe.ReplaceAllString(s, " ")
	s = pvMentionTokenRe.ReplaceAllString(s, " ")
	s = pvHashtagRe.ReplaceAllString(s, " ")
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func pvLatinWordCount(s string) int {
	count := 0
	curLen := 0
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			curLen++
		} else {
			if curLen >= 2 {
				count++
			}
			curLen = 0
		}
	}
	if curLen >= 2 {
		count++
	}
	return count
}

// validatePublishableWorkPrompt checks whether a prompt is real and valid for public Works (#797).
func validatePublishableWorkPrompt(prompt string) (bool, string) {
	raw := strings.TrimSpace(prompt)
	if raw == "" {
		return false, "发布公开作品必须附带有效的提示词"
	}
	body := strings.TrimSpace(pvWorkTagBlockRe.ReplaceAllString(raw, ""))
	if body == "" || pvWorkPlaceholders[strings.ToLower(body)] {
		return false, "作品提示词不能为占位文本，请提供具体的画面描述"
	}
	core := pvStripCore(body)
	if core == "" {
		return false, "作品提示词缺少有效画面描述"
	}
	if pvHasCJK(core) {
		if len([]rune(core)) < 4 {
			return false, "作品提示词过于简短，无法复现画面效果"
		}
	} else {
		if len([]rune(core)) < 8 {
			return false, "作品提示词过于简短，无法复现画面效果"
		}
	}
	return true, ""
}

// validatePublishableInspirationPrompt checks whether a text looks like a real image prompt (#797).
func validatePublishableInspirationPrompt(prompt string) (bool, string) {
	raw := strings.TrimSpace(prompt)
	if raw == "" {
		return false, "缺少提示词内容"
	}
	low := strings.ToLower(raw)
	for _, bp := range pvInspBoilerplate {
		if strings.Contains(low, bp) {
			return false, "内容疑似网页按钮或站点简介，并非生图提示词"
		}
	}

	rawLines := strings.Split(raw, "\n")
	var lines []string
	mentionLines := 0
	for _, ln := range rawLines {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		lines = append(lines, t)
		if pvMentionLineRe.MatchString(t) {
			mentionLines++
		}
	}
	if len(lines) > 0 {
		if mentionLines >= 2 && mentionLines*2 >= len(lines) {
			return false, "内容疑似社交评论回复，并非生图提示词"
		}
		if pvMentionLineRe.MatchString(lines[0]) && len([]rune(raw)) < 220 {
			return false, "内容疑似社交评论回复，并非生图提示词"
		}
	}

	withoutURLs := strings.TrimSpace(pvURLRe.ReplaceAllString(raw, " "))
	core := pvStripCore(raw)
	if core == "" {
		return false, "缺少有效画面描述（仅含链接或符号）"
	}

	normPlain := strings.ToLower(strings.TrimFunc(withoutURLs, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("?!？！。.,，~～", r)
	}))
	if pvInspExactJunk[normPlain] {
		return false, "内容过于宽泛或为非提示词文本"
	}

	coreRunes := len([]rune(core))
	if pvHasCJK(core) {
		if coreRunes < 12 {
			return false, "提示词过短，缺少有效画面描述"
		}
	} else {
		if coreRunes < 20 || pvLatinWordCount(withoutURLs) < 4 {
			return false, "提示词过短，缺少有效画面描述"
		}
	}

	trimmedEnd := strings.TrimSpace(raw)
	if coreRunes < 30 && (strings.HasSuffix(trimmedEnd, "?") || strings.HasSuffix(trimmedEnd, "？")) {
		hasCue := false
		for _, cue := range pvVisualCueWords {
			if strings.Contains(low, cue) {
				hasCue = true
				break
			}
		}
		if !hasCue {
			return false, "内容疑似提问对话，并非生图提示词"
		}
	}

	return true, ""
}

// runPublishableWorkPrompt extracts the best real, publicly safe prompt for a local Run.
func runPublishableWorkPrompt(run store.Run) (string, bool, string) {
	candidates := []string{
		strings.TrimSpace(run.OriginalRequest),
	}
	for _, im := range run.Images {
		if im.Status == "done" {
			if p := strings.TrimSpace(im.Prompt); p != "" {
				candidates = append(candidates, p)
				break
			}
		}
	}
	if p := strings.TrimSpace(run.PromptZh); p != "" {
		candidates = append(candidates, p)
	}
	if p := strings.TrimSpace(run.Title); p != "" {
		candidates = append(candidates, p)
	}
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		// Never leak local custom MY-* private definitions
		if strings.Contains(cand, "MY-S-") || strings.Contains(cand, "MY-L-") {
			continue
		}
		if ok, _ := validatePublishableWorkPrompt(cand); ok {
			return cand, true, ""
		}
	}
	_, reason := validatePublishableWorkPrompt(firstStr(strings.TrimSpace(run.OriginalRequest), strings.TrimSpace(run.Title)))
	return "", false, reason
}

func annotateInspirationPromptValidity(it *inspirationItem) {
	if it == nil {
		return
	}
	cand := firstStr(strings.TrimSpace(it.Prompt), strings.TrimSpace(it.PromptZh), strings.TrimSpace(it.RawText))
	ok, reason := validatePublishableInspirationPrompt(cand)
	it.PromptInvalid = !ok
	if !ok {
		it.PromptInvalidReason = reason
	} else {
		it.PromptInvalidReason = ""
	}
}
