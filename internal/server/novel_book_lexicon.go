package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const novelBookLexiconVersion = 2

type NovelLexiconEntry struct {
	Term         string   `json:"term"`
	Kind         string   `json:"kind"` // work_title | quoted_entity
	Count        int      `json:"count"`
	FirstSegment int      `json:"firstSegment"`
	Segments     []int    `json:"segments,omitempty"`
	Contexts     []string `json:"contexts,omitempty"`
}

type NovelBookLexicon struct {
	Version    int                 `json:"version"`
	BookID     string              `json:"bookId"`
	TotalBytes int                 `json:"totalBytes"`
	Entries    []NovelLexiconEntry `json:"entries"`
}

var commonQuotedDialogueStopwords = map[string]bool{
	"什么": true, "怎么": true, "不错": true, "好吧": true, "走吧": true, "是谁": true,
	"明白": true, "多谢": true, "不敢": true, "住手": true, "小心": true, "快走": true,
	"救命": true, "师父": true, "师兄": true, "师弟": true, "公子": true, "大人": true,
	"前辈": true, "小子": true, "哈哈": true, "呵呵": true, "哼哼": true, "原来": true,
	"果然": true, "难道": true, "未必": true, "正是": true, "可以": true, "不行": true,
	"不好": true, "快看": true, "别动": true, "噗通": true, "扑通": true, "咯噔": true,
	"滋滋": true, "砰砰": true, "砰砰砰": true, "咕咚": true, "嗡嗡": true, "嘎嘣": true,
	"嘎吱": true, "咯吱": true, "咔嚓": true, "咔嗒": true, "噗噗": true, "啪嗒": true,
	"哗啦": true, "轰隆": true, "轰轰": true, "叮当": true, "呼啦": true, "沙沙": true,
	"呼呼": true, "刷刷": true, "嗒嗒": true, "嗤嗤": true, "嗖嗖": true, "咚咚": true,
}

func isPlausibleEntityTerm(term string, allowLonger bool) bool {
	rs := []rune(strings.TrimSpace(term))
	maxLen := 7
	if allowLonger {
		maxLen = 12
	}
	if len(rs) < 2 || len(rs) > maxLen {
		return false
	}
	if commonQuotedDialogueStopwords[string(rs)] {
		return false
	}
	for _, r := range rs {
		if unicode.IsSpace(r) || strings.ContainsRune("，。！？；：、,.!?;:\"'“”‘’（）()[]【】<>《》…—~·", r) {
			return false
		}
	}
	// Reject conversational phrases ending in modal particles
	last := rs[len(rs)-1]
	if !allowLonger && strings.ContainsRune("吗呢吧啊呀哦啦嘛么了的", last) {
		return false
	}
	return true
}

func extractSnippetAroundByte(segText string, bytePos, termByteLen int) string {
	const radiusRunes = 28
	before := segText[:bytePos]
	after := segText[minInt(len(segText), bytePos+termByteLen):]

	// Walk back radiusRunes runes
	bStart := len(before)
	for i := 0; i < radiusRunes && bStart > 0; i++ {
		_, sz := utf8.DecodeLastRuneInString(before[:bStart])
		if sz <= 0 {
			break
		}
		bStart -= sz
	}
	// Walk forward radiusRunes runes
	aEnd := 0
	for i := 0; i < radiusRunes && aEnd < len(after); i++ {
		_, sz := utf8.DecodeRuneInString(after[aEnd:])
		if sz <= 0 {
			break
		}
		aEnd += sz
	}
	raw := before[bStart:] + segText[bytePos:minInt(len(segText), bytePos+termByteLen)] + after[:aEnd]
	clean := strings.Join(strings.Fields(raw), " ")
	return strings.TrimSpace(clean)
}

func scanDelimitedTermsInSegment(
	segText string,
	segIdx int,
	openMark, closeMark string,
	kind string,
	allowLonger bool,
	bookTitleClean string,
	acc map[string]*NovelLexiconEntry,
) {
	cursor := 0
	openLen := len(openMark)
	closeLen := len(closeMark)
	for cursor < len(segText) {
		rel := strings.Index(segText[cursor:], openMark)
		if rel < 0 {
			break
		}
		startOpen := cursor + rel
		innerStart := startOpen + openLen
		// Look at most 48 bytes ahead for closing delimiter so unclosed quotes never scan far
		searchEnd := minInt(len(segText), innerStart+48)
		relClose := strings.Index(segText[innerStart:searchEnd], closeMark)
		if relClose < 0 {
			cursor = innerStart
			continue
		}
		term := strings.TrimSpace(segText[innerStart : innerStart+relClose])
		endClose := innerStart + relClose + closeLen
		cursor = endClose

		if !isPlausibleEntityTerm(term, allowLonger) {
			continue
		}
		if bookTitleClean != "" && strings.EqualFold(term, bookTitleClean) {
			continue
		}
		key := kind + "::" + term
		entry, ok := acc[key]
		if !ok {
			entry = &NovelLexiconEntry{
				Term:         term,
				Kind:         kind,
				FirstSegment: segIdx,
			}
			acc[key] = entry
		}
		entry.Count++
		if segIdx < entry.FirstSegment {
			entry.FirstSegment = segIdx
		}
		if len(entry.Segments) == 0 || entry.Segments[len(entry.Segments)-1] != segIdx {
			if len(entry.Segments) < 16 {
				entry.Segments = append(entry.Segments, segIdx)
			}
		}
		if len(entry.Contexts) < 2 {
			snip := extractSnippetAroundByte(segText, startOpen, endClose-startOpen)
			if snip != "" {
				dup := false
				for _, ex := range entry.Contexts {
					if ex == snip {
						dup = true
						break
					}
				}
				if !dup {
					entry.Contexts = append(entry.Contexts, fmt.Sprintf("[第%d章] %s", segIdx+1, snip))
				}
			}
		}
	}
}

// BuildNovelBookLexicon runs a zero-LLM-cost millisecond scan over the book's segments to
// index all 《…》 scriptures/manuals/books and recurring quoted proper nouns/artifacts (#382).
func BuildNovelBookLexicon(meta NovelBookMeta, content string) NovelBookLexicon {
	bookTitleClean := strings.Trim(strings.TrimSpace(meta.Title), "《》 ")
	acc := make(map[string]*NovelLexiconEntry, 128)

	if len(meta.Segments) == 0 && len(content) > 0 {
		scanDelimitedTermsInSegment(content, 0, "《", "》", "work_title", true, bookTitleClean, acc)
		scanDelimitedTermsInSegment(content, 0, "「", "」", "quoted_entity", false, bookTitleClean, acc)
		scanDelimitedTermsInSegment(content, 0, "“", "”", "quoted_entity", false, bookTitleClean, acc)
	} else {
		for i, seg := range meta.Segments {
			bs := maxInt(0, minInt(len(content), seg.ByteStart))
			be := maxInt(bs, minInt(len(content), seg.ByteEnd))
			if bs >= be {
				continue
			}
			segText := content[bs:be]
			scanDelimitedTermsInSegment(segText, i, "《", "》", "work_title", true, bookTitleClean, acc)
			scanDelimitedTermsInSegment(segText, i, "「", "」", "quoted_entity", false, bookTitleClean, acc)
			scanDelimitedTermsInSegment(segText, i, "“", "”", "quoted_entity", false, bookTitleClean, acc)
		}
	}

	entries := make([]NovelLexiconEntry, 0, len(acc))
	for _, e := range acc {
		// Keep ALL 《…》 titles (even 1 occurrence is high-signal for a book/manual/scripture!),
		// and keep quoted entities that appear >= 3 times (or across >= 2 chapters) to filter chatter.
		if e.Kind == "quoted_entity" && e.Count < 3 && len(e.Segments) < 2 {
			continue
		}
		entries = append(entries, *e)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Kind != entries[j].Kind {
			return entries[i].Kind == "work_title" // work_title first
		}
		if entries[i].FirstSegment != entries[j].FirstSegment {
			return entries[i].FirstSegment < entries[j].FirstSegment
		}
		return entries[i].Count > entries[j].Count
	})
	if len(entries) > 240 {
		entries = entries[:240]
	}

	return NovelBookLexicon{
		Version:    novelBookLexiconVersion,
		BookID:     meta.ID,
		TotalBytes: len(content),
		Entries:    entries,
	}
}

func saveNovelBookLexicon(bookID string, lex NovelBookLexicon) {
	dir := novelBookDir(bookID)
	if dir == "" {
		return
	}
	if raw, err := json.Marshal(lex); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "lexicon.json"), raw, 0o644)
	}
}

func EnsureNovelBookLexicon(meta NovelBookMeta, content string) NovelBookLexicon {
	dir := novelBookDir(meta.ID)
	if dir != "" {
		lexPath := filepath.Join(dir, "lexicon.json")
		if raw, err := os.ReadFile(lexPath); err == nil {
			var cached NovelBookLexicon
			if json.Unmarshal(raw, &cached) == nil &&
				cached.Version >= novelBookLexiconVersion &&
				cached.TotalBytes == len(content) {
				return cached
			}
		}
	}
	built := BuildNovelBookLexicon(meta, content)
	if meta.ID != "" {
		saveNovelBookLexicon(meta.ID, built)
	}
	return built
}

func formatLookaheadProbeFromLexicon(lex NovelBookLexicon, totalSegs int, afterSegIdx int, lookaheadWindow int) string {
	if len(lex.Entries) == 0 || totalSegs <= 1 || afterSegIdx < 0 {
		return ""
	}
	if lookaheadWindow <= 0 {
		lookaheadWindow = 25
	}
	maxSeg := minInt(totalSegs-1, afterSegIdx+lookaheadWindow)
	if afterSegIdx >= maxSeg {
		return ""
	}

	var upcoming []NovelLexiconEntry
	for _, e := range lex.Entries {
		if e.FirstSegment > afterSegIdx && e.FirstSegment <= maxSeg {
			upcoming = append(upcoming, e)
			if len(upcoming) >= 14 {
				break
			}
		}
	}
	if len(upcoming) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("【后文专名与伏笔真名探针索引（检索范围：第 %d~%d 章｜仅供统一物理真身与合并 aliases，严禁提前剧透到当前章台词）】\n", afterSegIdx+2, maxSeg+1))
	sb.WriteString("用法：若当前章出现指代性未命名物件/秘籍/人物（如“某人的旧书/无名古籍/神秘绿瓶/蒙面人”），且与下方后文揭晓专名的语境吻合，请直接用后文真名建档、将当前章指代词放入 aliases、填好 inscription（如书册真名）与 revealedAtSegment（首次揭晓章的 0-based 整数 segmentIndex），一步锁准物理外观！若当前章完全无关则忽略。\n")
	for _, e := range upcoming {
		label := e.Term
		if e.Kind == "work_title" {
			label = "《" + e.Term + "》"
		} else {
			label = "「" + e.Term + "」"
		}
		ctxNote := ""
		if len(e.Contexts) > 0 {
			ctxNote = "｜语境：" + e.Contexts[0]
		}
		sb.WriteString(fmt.Sprintf("- %s（首次出现：segmentIndex=%d 第%d章，全书共 %d 次%s）\n",
			label, e.FirstSegment, e.FirstSegment+1, e.Count, ctxNote))
	}
	return sb.String()
}

// BuildLookaheadProbeContextCached reads the cached lexicon.json directly without loading
// multi-megabyte full-book content into RAM unless the lexicon cache needs rebuilding (#396).
func BuildLookaheadProbeContextCached(meta NovelBookMeta, afterSegIdx int, lookaheadWindow int) string {
	if len(meta.Segments) <= 1 || afterSegIdx < 0 {
		return ""
	}
	if dir := novelBookDir(meta.ID); dir != "" {
		lexPath := filepath.Join(dir, "lexicon.json")
		if raw, err := os.ReadFile(lexPath); err == nil {
			var cached NovelBookLexicon
			if json.Unmarshal(raw, &cached) == nil && cached.Version >= novelBookLexiconVersion && cached.TotalBytes > 0 {
				return formatLookaheadProbeFromLexicon(cached, len(meta.Segments), afterSegIdx, lookaheadWindow)
			}
		}
	}
	content, err := loadNovelBookContent(meta.ID)
	if err != nil || len(content) == 0 {
		return ""
	}
	return BuildLookaheadProbeContext(meta, content, afterSegIdx, lookaheadWindow)
}

// BuildLookaheadProbeContext returns a compact, spoiler-guarded lookahead reference block
// listing 《…》 titles and recurring named artifacts/entities first revealed in upcoming chapters
// (afterSegIdx+1 .. afterSegIdx+lookaheadWindow) so early unnamed placeholders (like "墨大夫的旧书")
// can unify their physical identity and aliases up front without spoiling pre-reveal dialogue (#382).
func BuildLookaheadProbeContext(meta NovelBookMeta, content string, afterSegIdx int, lookaheadWindow int) string {
	if len(content) == 0 || len(meta.Segments) <= 1 || afterSegIdx < 0 {
		return ""
	}
	lex := EnsureNovelBookLexicon(meta, content)
	return formatLookaheadProbeFromLexicon(lex, len(meta.Segments), afterSegIdx, lookaheadWindow)
}

func isDescriptivePlaceholderPropName(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" {
		return true
	}
	return strings.Contains(s, "的") ||
		strings.Contains(s, "神秘") ||
		strings.Contains(s, "无名") ||
		strings.Contains(s, "未知") ||
		strings.Contains(s, "残卷") ||
		strings.HasPrefix(s, "旧") ||
		strings.HasPrefix(s, "古") ||
		strings.HasPrefix(s, "某") ||
		strings.HasPrefix(s, "一本") ||
		strings.HasPrefix(s, "一只")
}

// buildPropAssetSheetTheme builds a meta-label-leak-free prop reference sheet prompt (#382):
// - NEVER wraps a descriptive placeholder name like 「墨大夫的旧书」 in quotes (which caused image
//   models to typeset "墨大夫的旧书" onto book covers).
// - Enforces blank/pattern-only surfaces unless Inscription explicitly specifies in-world lettering.
func buildPropAssetSheetTheme(name, worldHint, desc, inscription string) string {
	cleanName := strings.Trim(strings.TrimSpace(name), "《》「」\"'“” ")
	cleanDesc := strings.TrimSpace(desc)
	cleanInsc := strings.Trim(strings.TrimSpace(inscription), "《》「」\"'“” ")

	// Strip accidental quoted placeholder name inside description
	if cleanName != "" && isDescriptivePlaceholderPropName(cleanName) {
		for _, wrapped := range []string{"「" + cleanName + "」", "《" + cleanName + "》", "“" + cleanName + "”", "\"" + cleanName + "\""} {
			cleanDesc = strings.ReplaceAll(cleanDesc, wrapped, "该器物")
		}
	}

	subjectHint := "关键叙事器物/古籍信物"
	if cleanName != "" && !isDescriptivePlaceholderPropName(cleanName) {
		subjectHint = cleanName + "（器物实体）"
	} else if cleanDesc == "" && cleanName != "" {
		// Extract the generic noun tail after "的" (e.g. "墨大夫的旧书" -> "古旧线装书册")
		if pos := strings.LastIndex(cleanName, "的"); pos >= 0 && pos+len("的") < len(cleanName) {
			subjectHint = strings.TrimSpace(cleanName[pos+len("的"):])
		} else {
			subjectHint = cleanName
		}
	}

	var letteringRule string
	if cleanInsc != "" {
		letteringRule = fmt.Sprintf("表面题字规范：器物或书封合理位置仅以古朴书体自然呈现「%s」字样，严禁印出任何其他现代说明标签。", cleanInsc)
	} else {
		forbidExtra := ""
		if cleanName != "" {
			forbidExtra = fmt.Sprintf("（严禁在封皮或器物上印出“%s”等设定名称字样）", cleanName)
		}
		letteringRule = "无字表面铁律：书册封皮或器物表面保持纯粹材质肌理、磨损痕迹或古朴暗纹，严禁印出任何现代汉字标签、书名文字或说明字符" + forbidExtra + "。"
	}

	if cleanDesc == "" {
		cleanDesc = subjectHint + "，质感写实考究"
	}
	return fmt.Sprintf("小说关键道具独立美术设定图（主体类型：%s）。%s外观材质与造型结构细节：%s。%s硬性要求：干净浅色纯背景居中展示该单一道具的清晰结构与材质细节，画面中严禁出现任何人物、手部或多余杂物。",
		subjectHint, worldHint, cleanDesc, letteringRule)
}
