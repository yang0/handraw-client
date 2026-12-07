package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/appdir"
)

const (
	novelTargetSegmentRunes = 3200
	novelMaxSegmentRunes    = 5200
	novelDefaultWindowRunes = 12000
	novelMaxWindowRunes     = 40000
	novelBookIndexVersion   = 2
)

var (
	reOptionalHeadingLine = regexp.MustCompile(`(?i)^\s*(?:(?:第[一二三四五六七八九十百千万零〇两廿卅0-9]+[卷集部篇](?:\s+[^第\r\n]{1,20})?\s+)?第[一二三四五六七八九十百千万零〇两廿卅0-9]+[章节回幕篇](?:[\s:：、\-—·].*)?|Chapter\s+\d+(?:[\s:：.\-—].*)?|【第[^】]{1,24}】(?:[\s:：、\-—·].*)?|(?:楔子|序章|引子|尾声|番外)(?:[\s:：、\-—·一二三四五六七八九十0-9].*)?)\s*$`)
	reBoilerplateNoise    = regexp.MustCompile(`(?i)(?:制作说明|版权信息|知轩藏书|多看\s*\d|定价[:：]|仅供个人学习|请勿用于商业|本书由.+整理|txt下载|电子书免费)`)
)

type NovelSegment struct {
	Index     int    `json:"index"`
	ByteStart int    `json:"byteStart"`
	ByteEnd   int    `json:"byteEnd"`
	RuneStart int    `json:"runeStart"`
	RuneCount int    `json:"runeCount"`
	Title     string `json:"title"`
	HasHeader bool   `json:"hasHeader,omitempty"`
	Preview   string `json:"preview"`
}

type NovelBookMeta struct {
	ID              string         `json:"id"`
	IndexVersion    int            `json:"indexVersion,omitempty"`
	Title           string         `json:"title"`
	FileName        string         `json:"fileName,omitempty"`
	TotalBytes      int            `json:"totalBytes"`
	TotalRunes      int            `json:"totalRunes"`
	StoryStartRune  int            `json:"storyStartRune"`
	StructureKind   string         `json:"structureKind"` // unstructured_blocks | chapters | mixed
	DetectedHeaders int            `json:"detectedHeaders"`
	SegmentCount    int            `json:"segmentCount"`
	CreatedAt       int64          `json:"createdAt"`
	Segments        []NovelSegment `json:"segments,omitempty"`
}

type NovelSearchHit struct {
	Index        int     `json:"index"`
	RuneOffset   int     `json:"runeOffset"`
	Percent      float64 `json:"percent"`
	SegmentIndex int     `json:"segmentIndex"`
	SegmentTitle string  `json:"segmentTitle"`
	Snippet      string  `json:"snippet"`
}

func novelBooksRootDir() string {
	dir := filepath.Join(appdir.Root(), "novels")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

var reValidBookID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func novelBookDir(bookID string) string {
	trimmed := strings.TrimSpace(bookID)
	if trimmed == "" || !reValidBookID.MatchString(trimmed) {
		return ""
	}
	return filepath.Join(novelBooksRootDir(), trimmed)
}

func isLikelyHeadingLine(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	rc := utf8.RuneCountInString(trimmed)
	if rc > 38 {
		return false
	}
	if strings.HasPrefix(trimmed, "“") || strings.HasPrefix(trimmed, "\"") || strings.HasPrefix(trimmed, "「") {
		return false
	}
	if strings.HasSuffix(trimmed, "。") || strings.HasSuffix(trimmed, "！") || strings.HasSuffix(trimmed, "？") || strings.HasSuffix(trimmed, "，") {
		return false
	}
	return reOptionalHeadingLine.MatchString(trimmed)
}

func isLikelyShortSubtitle(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	rc := utf8.RuneCountInString(trimmed)
	if rc < 2 || rc > 18 {
		return false
	}
	for _, forbid := range []string{"。", "！", "？", "，", "“", "”", "「", "」", "：", ":"} {
		if strings.Contains(trimmed, forbid) {
			return false
		}
	}
	return !reOptionalHeadingLine.MatchString(trimmed)
}

func makeSnippetLead(text string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed == "" {
		return ""
	}
	r := []rune(collapsed)
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "…"
}

// splitGiantLineBySentence breaks an unstructured mega-paragraph (e.g. 50,000 chars with no \n)
// along natural sentence punctuation near targetRunes so it never cuts mid-sentence.
func splitGiantLineBySentence(line string, baseByte int, baseRune int) []struct {
	byteStart int
	byteEnd   int
	runeStart int
	runeCount int
	text      string
} {
	var parts []struct {
		byteStart int
		byteEnd   int
		runeStart int
		runeCount int
		text      string
	}
	startByte := 0
	startRune := 0
	curRunes := 0
	lastGoodBreakByte := -1
	lastGoodBreakRune := 0
	totalRunes := 0

	for idx, r := range line {
		nextByte := idx + utf8.RuneLen(r)
		curRunes++
		totalRunes++
		if r == '。' || r == '！' || r == '？' || r == '”' || r == '」' || r == '；' || r == '.' || r == '!' || r == '?' {
			lastGoodBreakByte = nextByte
			lastGoodBreakRune = totalRunes
		}
		if curRunes >= novelTargetSegmentRunes && lastGoodBreakByte > startByte {
			parts = append(parts, struct {
				byteStart int
				byteEnd   int
				runeStart int
				runeCount int
				text      string
			}{
				byteStart: baseByte + startByte,
				byteEnd:   baseByte + lastGoodBreakByte,
				runeStart: baseRune + startRune,
				runeCount: lastGoodBreakRune - startRune,
				text:      line[startByte:lastGoodBreakByte],
			})
			curRunes = totalRunes - lastGoodBreakRune
			startByte = lastGoodBreakByte
			startRune = lastGoodBreakRune
			lastGoodBreakByte = -1
		} else if curRunes >= novelMaxSegmentRunes {
			parts = append(parts, struct {
				byteStart int
				byteEnd   int
				runeStart int
				runeCount int
				text      string
			}{
				byteStart: baseByte + startByte,
				byteEnd:   baseByte + nextByte,
				runeStart: baseRune + startRune,
				runeCount: totalRunes - startRune,
				text:      line[startByte:nextByte],
			})
			curRunes = 0
			startByte = nextByte
			startRune = totalRunes
			lastGoodBreakByte = -1
		}
	}
	if startByte < len(line) {
		parts = append(parts, struct {
			byteStart int
			byteEnd   int
			runeStart int
			runeCount int
			text      string
		}{
			byteStart: baseByte + startByte,
			byteEnd:   baseByte + len(line),
			runeStart: baseRune + startRune,
			runeCount: totalRunes - startRune,
			text:      line[startByte:],
		})
	}
	return parts
}

// IndexNovelContent indexes ANY novel text (from 100% unstructured plain text with zero
// chapter headings up to multi-million-word serialized novels) into O(1)-seekable narrative
// segments aligned to natural paragraph/sentence boundaries (#312).
func IndexNovelContent(bookID, title, fileName, normalizedUTF8 string) NovelBookMeta {
	type lineSpan struct {
		byteStart int
		byteEnd   int
		runeStart int
		runeCount int
		raw       string
		trimmed   string
	}

	var spans []lineSpan
	bytePos := 0
	runePos := 0
	for bytePos < len(normalizedUTF8) {
		nl := strings.IndexByte(normalizedUTF8[bytePos:], '\n')
		var lineEnd int
		var nextBytePos int
		if nl < 0 {
			lineEnd = len(normalizedUTF8)
			nextBytePos = len(normalizedUTF8)
		} else {
			lineEnd = bytePos + nl
			nextBytePos = lineEnd + 1
		}
		rawLine := normalizedUTF8[bytePos:lineEnd]
		rc := utf8.RuneCountInString(rawLine)
		if rc > novelMaxSegmentRunes {
			subParts := splitGiantLineBySentence(rawLine, bytePos, runePos)
			for _, sp := range subParts {
				spans = append(spans, lineSpan{
					byteStart: sp.byteStart,
					byteEnd:   sp.byteEnd,
					runeStart: sp.runeStart,
					runeCount: sp.runeCount,
					raw:       sp.text,
					trimmed:   strings.TrimSpace(sp.text),
				})
			}
		} else {
			spans = append(spans, lineSpan{
				byteStart: bytePos,
				byteEnd:   nextBytePos,
				runeStart: runePos,
				runeCount: rc + (nextBytePos - lineEnd),
				raw:       rawLine,
				trimmed:   strings.TrimSpace(rawLine),
			})
		}
		runePos += rc + (nextBytePos - lineEnd)
		bytePos = nextBytePos
	}

	var segments []NovelSegment
	curStartIdx := 0
	curRunes := 0
	curHeader := ""
	detectedHeaders := 0

	flushSegment := func(endIdxExclusive int) {
		if endIdxExclusive <= curStartIdx || curStartIdx >= len(spans) {
			return
		}
		bStart := spans[curStartIdx].byteStart
		bEnd := spans[endIdxExclusive-1].byteEnd
		rStart := spans[curStartIdx].runeStart
		rCount := 0
		var bodyBuf strings.Builder
		for k := curStartIdx; k < endIdxExclusive; k++ {
			rCount += spans[k].runeCount
			if bodyBuf.Len() < 420 && spans[k].trimmed != "" {
				if curHeader != "" && k == curStartIdx {
					continue
				}
				if bodyBuf.Len() > 0 {
					bodyBuf.WriteByte(' ')
				}
				bodyBuf.WriteString(spans[k].trimmed)
			}
		}
		if strings.TrimSpace(normalizedUTF8[bStart:bEnd]) == "" {
			curStartIdx = endIdxExclusive
			curRunes = 0
			curHeader = ""
			return
		}
		preview := makeSnippetLead(bodyBuf.String(), 85)
		segIdx := len(segments)
		segTitle := curHeader
		hasHdr := segTitle != ""
		if segTitle == "" {
			wanStart := float64(rStart) / 10000.0
			lead := makeSnippetLead(bodyBuf.String(), 18)
			if lead != "" {
				segTitle = fmt.Sprintf("片段 %03d（%.1f万字）· %s", segIdx+1, wanStart, lead)
			} else {
				segTitle = fmt.Sprintf("片段 %03d（%.1f万字）", segIdx+1, wanStart)
			}
		}
		segments = append(segments, NovelSegment{
			Index:     segIdx,
			ByteStart: bStart,
			ByteEnd:   bEnd,
			RuneStart: rStart,
			RuneCount: rCount,
			Title:     segTitle,
			HasHeader: hasHdr,
			Preview:   preview,
		})
		curStartIdx = endIdxExclusive
		curRunes = 0
		curHeader = ""
	}

	for i := 0; i < len(spans); i++ {
		tr := spans[i].trimmed
		if isLikelyHeadingLine(tr) {
			if curRunes >= 180 {
				flushSegment(i)
			}
			headerTitle := tr
			// Look ahead up to 3 blank lines for a standalone short subtitle (e.g. "第一章\n\n山边小村")
			for j := i + 1; j < len(spans) && j <= i+3; j++ {
				if spans[j].trimmed == "" {
					continue
				}
				if isLikelyShortSubtitle(spans[j].trimmed) && utf8.RuneCountInString(headerTitle) <= 12 {
					headerTitle = headerTitle + " " + spans[j].trimmed
				}
				break
			}
			if curHeader == "" {
				curHeader = headerTitle
				detectedHeaders++
			}
			curRunes += spans[i].runeCount
			continue
		}

		curRunes += spans[i].runeCount
		// Even inside an unstructured book or an ultra-long chapter, split cleanly at paragraph breaks!
		if curRunes >= novelTargetSegmentRunes && tr != "" {
			if curHeader == "" || curRunes >= novelMaxSegmentRunes*2 {
				flushSegment(i + 1)
			}
		}
	}
	flushSegment(len(spans))

	// Detect leading ebook copyright/제작说明 noise block so "黄金开篇" jumps straight into story text.
	storyStartRune := 0
	if len(segments) > 1 {
		seg0Text := normalizedUTF8[segments[0].ByteStart:segments[0].ByteEnd]
		if segments[0].RuneCount < 900 && reBoilerplateNoise.MatchString(seg0Text) {
			storyStartRune = segments[1].RuneStart
		} else if segments[1].HasHeader && !segments[0].HasHeader && segments[0].RuneCount < 1200 {
			storyStartRune = segments[1].RuneStart
		}
	}

	structureKind := "unstructured_blocks"
	if len(segments) > 0 {
		ratio := float64(detectedHeaders) / float64(len(segments))
		if detectedHeaders >= 3 && ratio >= 0.65 {
			structureKind = "chapters"
		} else if detectedHeaders >= 2 {
			structureKind = "mixed"
		}
	}

	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" && fileName != "" {
		base := filepath.Base(fileName)
		ext := filepath.Ext(base)
		cleanTitle = strings.TrimSpace(strings.TrimSuffix(base, ext))
		cleanTitle = strings.Trim(cleanTitle, "《》 ")
	}
	if cleanTitle == "" {
		cleanTitle = "导入长篇小说"
	}

	return NovelBookMeta{
		ID:              bookID,
		IndexVersion:    novelBookIndexVersion,
		Title:           cleanTitle,
		FileName:        fileName,
		TotalBytes:      len(normalizedUTF8),
		TotalRunes:      runePos,
		StoryStartRune:  storyStartRune,
		StructureKind:   structureKind,
		DetectedHeaders: detectedHeaders,
		SegmentCount:    len(segments),
		CreatedAt:       time.Now().Unix(),
		Segments:        segments,
	}
}

func saveNovelBook(title, fileName, rawText string) (NovelBookMeta, error) {
	cleaned := strings.TrimPrefix(rawText, "\uFEFF")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	if strings.TrimSpace(cleaned) == "" {
		return NovelBookMeta{}, bad("小说内容为空")
	}

	sum := sha256.Sum256([]byte(cleaned))
	bookID := "nbook_" + hex.EncodeToString(sum[:6])
	dir := novelBookDir(bookID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return NovelBookMeta{}, err
	}

	contentPath := filepath.Join(dir, "content.txt")
	metaPath := filepath.Join(dir, "meta.json")

	// Fast path if identical book was already indexed on disk at current index version.
	if existingMeta, err := loadNovelBookMeta(bookID); err == nil && existingMeta.TotalBytes == len(cleaned) && existingMeta.IndexVersion >= novelBookIndexVersion {
		if strings.TrimSpace(title) != "" && existingMeta.Title != strings.TrimSpace(title) {
			existingMeta.Title = strings.TrimSpace(title)
			if mb, mErr := json.Marshal(existingMeta); mErr == nil {
				_ = os.WriteFile(metaPath, mb, 0o644)
			}
		}
		return existingMeta, nil
	}

	if err := os.WriteFile(contentPath, []byte(cleaned), 0o644); err != nil {
		return NovelBookMeta{}, err
	}
	meta := IndexNovelContent(bookID, title, fileName, cleaned)
	mb, err := json.Marshal(meta)
	if err != nil {
		return NovelBookMeta{}, err
	}
	if err := os.WriteFile(metaPath, mb, 0o644); err != nil {
		return NovelBookMeta{}, err
	}
	saveNovelBookLexicon(bookID, BuildNovelBookLexicon(meta, cleaned))
	return meta, nil
}

func loadNovelBookMeta(bookID string) (NovelBookMeta, error) {
	dir := novelBookDir(bookID)
	if dir == "" {
		return NovelBookMeta{}, notFound("无效的书源 ID")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return NovelBookMeta{}, notFound("找不到已导入的小说书源，请重新导入文件")
	}
	var meta NovelBookMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return NovelBookMeta{}, err
	}
	// Transparently upgrade previously indexed books whose chapter titles (e.g. "第一章 山边小村")
	// were missed before IndexVersion 2 (#343).
	if meta.IndexVersion < novelBookIndexVersion {
		if contentRaw, cErr := os.ReadFile(filepath.Join(dir, "content.txt")); cErr == nil && len(contentRaw) > 0 {
			upgraded := IndexNovelContent(meta.ID, meta.Title, meta.FileName, string(contentRaw))
			if meta.CreatedAt > 0 {
				upgraded.CreatedAt = meta.CreatedAt
			}
			if mb, mErr := json.Marshal(upgraded); mErr == nil {
				_ = os.WriteFile(filepath.Join(dir, "meta.json"), mb, 0o644)
			}
			return upgraded, nil
		}
	}
	return meta, nil
}

func loadNovelBookContent(bookID string) (string, error) {
	dir := novelBookDir(bookID)
	if dir == "" {
		return "", notFound("无效的书源 ID")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "content.txt"))
	if err != nil {
		return "", notFound("找不到小说原文缓存，请重新导入文件")
	}
	return string(raw), nil
}

// runeOffsetToByteOffset maps a character offset to an exact UTF-8 byte offset using
// the indexed segments in O(log S + segment_size) instead of scanning millions of runes!
func runeOffsetToByteOffset(meta NovelBookMeta, content string, targetRune int) (byteOff int, actualRune int, segIdx int) {
	if targetRune <= 0 || len(meta.Segments) == 0 {
		return 0, 0, 0
	}
	if targetRune >= meta.TotalRunes {
		return len(content), meta.TotalRunes, len(meta.Segments) - 1
	}
	idx := sort.Search(len(meta.Segments), func(i int) bool {
		return meta.Segments[i].RuneStart+meta.Segments[i].RuneCount > targetRune
	})
	if idx >= len(meta.Segments) {
		idx = len(meta.Segments) - 1
	}
	seg := meta.Segments[idx]
	rem := targetRune - seg.RuneStart
	if rem <= 0 {
		return seg.ByteStart, seg.RuneStart, idx
	}
	bPos := seg.ByteStart
	rPos := seg.RuneStart
	for bPos < seg.ByteEnd && bPos < len(content) && rem > 0 {
		_, sz := utf8.DecodeRuneInString(content[bPos:])
		bPos += sz
		rPos++
		rem--
	}
	return bPos, rPos, idx
}

// snapByteWindowToParagraphs adjusts [startByte, endByte] outward/inward slightly so extracted
// excerpts always begin and end on clean paragraph or sentence boundaries (never mid-word).
func snapByteWindowToParagraphs(content string, startByte, endByte int) (int, int) {
	if startByte < 0 {
		startByte = 0
	}
	if endByte > len(content) {
		endByte = len(content)
	}
	if startByte >= endByte {
		return 0, minInt(len(content), 1000)
	}
	if startByte > 0 {
		// Look backward up to 300 bytes for '\n', else forward up to 300 bytes for '\n' or '。'
		backLimit := maxInt(0, startByte-300)
		if nl := strings.LastIndexByte(content[backLimit:startByte], '\n'); nl >= 0 {
			startByte = backLimit + nl + 1
		} else {
			fwdLimit := minInt(endByte, startByte+300)
			if nlFwd := strings.IndexByte(content[startByte:fwdLimit], '\n'); nlFwd >= 0 {
				startByte = startByte + nlFwd + 1
			}
		}
	}
	if endByte < len(content) {
		fwdLimit := minInt(len(content), endByte+450)
		if nl := strings.IndexByte(content[endByte:fwdLimit], '\n'); nl >= 0 {
			endByte = endByte + nl
		} else if idxP := strings.IndexAny(content[endByte:fwdLimit], "。！？\n"); idxP >= 0 {
			_, sz := utf8.DecodeRuneInString(content[endByte+idxP:])
			endByte = endByte + idxP + sz
		}
	}
	for startByte < endByte && !utf8.RuneStart(content[startByte]) {
		startByte++
	}
	for endByte < len(content) && !utf8.RuneStart(content[endByte]) {
		endByte++
	}
	return startByte, endByte
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func sliceNovelByRuneWindow(meta NovelBookMeta, content string, startRune, windowRunes int) map[string]any {
	if windowRunes < 1500 {
		windowRunes = novelDefaultWindowRunes
	}
	if windowRunes > novelMaxWindowRunes {
		windowRunes = novelMaxWindowRunes
	}
	if startRune < 0 {
		startRune = 0
	}
	if startRune >= meta.TotalRunes && meta.TotalRunes > 0 {
		startRune = maxInt(0, meta.TotalRunes-windowRunes)
	}
	endTargetRune := minInt(meta.TotalRunes, startRune+windowRunes)

	bStart, _, segStart := runeOffsetToByteOffset(meta, content, startRune)
	bEnd, _, segEnd := runeOffsetToByteOffset(meta, content, endTargetRune)
	bStart, bEnd = snapByteWindowToParagraphs(content, bStart, bEnd)

	extracted := strings.TrimSpace(content[bStart:bEnd])
	extractedRunes := utf8.RuneCountInString(extracted)
	actualEndRune := minInt(meta.TotalRunes, startRune+extractedRunes)

	pctStart := 0.0
	pctEnd := 100.0
	if meta.TotalRunes > 0 {
		pctStart = float64(startRune) * 100.0 / float64(meta.TotalRunes)
		pctEnd = float64(actualEndRune) * 100.0 / float64(meta.TotalRunes)
	}
	label := fmt.Sprintf("%.1f%%~%.1f%%（%.2f万~%.2f万字，共 %d 字）",
		pctStart, pctEnd, float64(startRune)/10000.0, float64(actualEndRune)/10000.0, extractedRunes)

	return map[string]any{
		"bookId":        meta.ID,
		"sliceMode":     "char_window",
		"text":          extracted,
		"runeCount":     extractedRunes,
		"startRune":     startRune,
		"endRune":       actualEndRune,
		"nextStartRune": actualEndRune,
		"hasMore":       actualEndRune < meta.TotalRunes,
		"percentStart":  pctStart,
		"percentEnd":    pctEnd,
		"segmentStart":  segStart,
		"segmentEnd":    segEnd,
		"label":         label,
	}
}

func findStoryStartSegmentIndex(meta NovelBookMeta) int {
	if len(meta.Segments) == 0 {
		return 0
	}
	for i, sg := range meta.Segments {
		if sg.RuneStart >= meta.StoryStartRune {
			return i
		}
	}
	return 0
}

// sliceNovelBySegments extracts strictly the exact chapter/segment range [segStart..segEnd]
// without pulling trailing chapters into the text box (#343).
func sliceNovelBySegments(meta NovelBookMeta, content string, segStart, segEnd int) map[string]any {
	if len(meta.Segments) == 0 {
		return sliceNovelByRuneWindow(meta, content, 0, novelDefaultWindowRunes)
	}
	s0 := maxInt(0, minInt(len(meta.Segments)-1, segStart))
	s1 := maxInt(s0, minInt(len(meta.Segments)-1, segEnd))
	bStart := meta.Segments[s0].ByteStart
	bEnd := meta.Segments[s1].ByteEnd
	rStart := meta.Segments[s0].RuneStart
	rawSegText := content[bStart:bEnd]
	rc := utf8.RuneCountInString(rawSegText)
	if rc > novelMaxWindowRunes {
		// Cap safely at novelMaxWindowRunes so an extreme multi-hundred-chapter selection never blows up LLM context.
		res := sliceNovelByRuneWindow(meta, content, rStart, novelMaxWindowRunes)
		res["truncated"] = true
		return res
	}
	extracted := strings.TrimSpace(rawSegText)
	extractedRunes := utf8.RuneCountInString(extracted)
	endRune := minInt(meta.TotalRunes, rStart+rc)
	pctStart := 0.0
	pctEnd := 100.0
	if meta.TotalRunes > 0 {
		pctStart = float64(rStart) * 100.0 / float64(meta.TotalRunes)
		pctEnd = float64(endRune) * 100.0 / float64(meta.TotalRunes)
	}

	title0 := strings.TrimSpace(meta.Segments[s0].Title)
	if title0 == "" {
		title0 = fmt.Sprintf("第 %d 段", s0+1)
	}
	label := fmt.Sprintf("%s（共 %d 字）", title0, extractedRunes)
	if s1 > s0 {
		title1 := strings.TrimSpace(meta.Segments[s1].Title)
		if title1 == "" {
			title1 = fmt.Sprintf("第 %d 段", s1+1)
		}
		label = fmt.Sprintf("%s ~ %s（共 %d 章 · %d 字）", title0, title1, s1-s0+1, extractedRunes)
	}

	return map[string]any{
		"bookId":           meta.ID,
		"sliceMode":        "segments",
		"text":             extracted,
		"runeCount":        extractedRunes,
		"startRune":        rStart,
		"endRune":          endRune,
		"nextStartRune":    endRune,
		"nextSegmentIndex": s1 + 1,
		"hasMore":          s1+1 < len(meta.Segments),
		"percentStart":     pctStart,
		"percentEnd":       pctEnd,
		"segmentStart":     s0,
		"segmentEnd":       s1,
		"truncated":        false,
		"label":            label,
	}
}

type NovelBookHistory struct {
	HasPreviousChapters bool   `json:"hasPreviousChapters"`
	ChapterCount        int    `json:"chapterCount,omitempty"`
	Style               string `json:"style,omitempty"`
	ProjectID           string `json:"projectId,omitempty"`
	BibleID             string `json:"bibleId,omitempty"`
	EraSpec             string `json:"eraSpec,omitempty"`
	NarrativePOV        string `json:"narrativePov,omitempty"`
	LastCanvasID        string `json:"lastCanvasId,omitempty"`
	LastCanvasName      string `json:"lastCanvasName,omitempty"`
	Source              string `json:"source,omitempty"`
	UpdatedAt           string `json:"updatedAt,omitempty"`
}

func normalizeBookMatchKey(s string) string {
	t := strings.TrimSpace(strings.ToLower(s))
	t = strings.Trim(t, "《》\"'“”()（）[]【】 ")
	// Strip chapter suffixes such as "·第1章", "·第一章 山边小村", "-第2章"
	for _, sep := range []string{"·第", "·", "-第", "_第", " 第"} {
		if idx := strings.Index(t, sep); idx > 0 {
			prefix := strings.TrimSpace(t[:idx])
			if utf8.RuneCountInString(prefix) >= 2 {
				t = prefix
				break
			}
		}
	}
	return strings.TrimSpace(t)
}

func bookTitleMatchesCandidate(bookKey, candTitle string) bool {
	if bookKey == "" {
		return false
	}
	ck := normalizeBookMatchKey(candTitle)
	if ck == "" {
		return false
	}
	return ck == bookKey
}

type novelBookHistoryResolver struct {
	projects []struct {
		proj      *NovelProject
		updatedAt string
	}
	canvases []struct {
		docID            string
		docName          string
		updatedAt        string
		bookIDs          []string
		titles           []string
		style            string
		hasExplicitStyle bool
		hasWork          bool
		eraSpec          string
		narrativePOV     string
		projectID        string
	}
	bibles []struct {
		docID     string
		bible     *NovelBible
		updatedAt string
	}
}

func (s *Server) newNovelBookHistoryResolver() *novelBookHistoryResolver {
	r := &novelBookHistoryResolver{}
	if s == nil || s.DB == nil {
		return r
	}
	if docs, err := s.DB.ListDocs(novelProjectDocKind, false); err == nil {
		for _, doc := range docs {
			var p NovelProject
			if json.Unmarshal(doc.Data, &p) != nil {
				continue
			}
			p.ID = doc.ID
			norm := NormalizeNovelProject(&p)
			if norm == nil {
				continue
			}
			r.projects = append(r.projects, struct {
				proj      *NovelProject
				updatedAt string
			}{proj: norm, updatedAt: firstStr(doc.UpdatedAt, norm.UpdatedAt)})
		}
	}
	if docs, err := s.DB.ListDocs("canvas", false); err == nil {
		for _, doc := range docs {
			var g struct {
				Nodes []map[string]any `json:"nodes"`
			}
			if json.Unmarshal(doc.Data, &g) != nil || len(g.Nodes) == 0 {
				continue
			}
			var bookIDs, titles []string
			var bookStyle, bibleStyle, dirStyle, eraSpec, pov, projID string
			hasExplicitStyle := false
			hasWork := false
			isNovel := false
			for _, n := range g.Nodes {
				nt, _ := n["type"].(string)
				switch nt {
				case "novel_book", "novel_source", "novel_bible", "novel_director", "novel_video":
					isNovel = true
				}
				if bid, _ := n["bookId"].(string); strings.TrimSpace(bid) != "" {
					bookIDs = append(bookIDs, strings.TrimSpace(bid))
				}
				if pid, _ := n["projectId"].(string); strings.TrimSpace(pid) != "" && projID == "" {
					projID = strings.TrimSpace(pid)
				}
				if tit, _ := n["novelTitle"].(string); strings.TrimSpace(tit) != "" {
					titles = append(titles, strings.TrimSpace(tit))
				}
				if era, _ := n["eraSpec"].(string); strings.TrimSpace(era) != "" && eraSpec == "" {
					eraSpec = strings.TrimSpace(era)
				}
				if pv, _ := n["narrativePov"].(string); strings.TrimSpace(pv) != "" && pov == "" {
					pov = strings.TrimSpace(pv)
				}
				if nt == "novel_book" {
					if st, _ := n["style"].(string); strings.TrimSpace(st) != "" {
						bookStyle = strings.TrimSpace(st)
						if picked, _ := n["styleUserPicked"].(bool); picked {
							hasExplicitStyle = true
						}
					}
				}
				if nt == "novel_bible" {
					if st, _ := n["style"].(string); strings.TrimSpace(st) != "" {
						bibleStyle = strings.TrimSpace(st)
						if picked, _ := n["styleUserPicked"].(bool); picked {
							hasExplicitStyle = true
						}
					}
					if chars, ok := n["characters"].([]any); ok && len(chars) > 0 {
						hasWork = true
					}
				}
				if nt == "novel_director" {
					if st, _ := n["style1"].(string); strings.TrimSpace(st) != "" {
						dirStyle = strings.TrimSpace(st)
						if picked, _ := n["styleUserPicked"].(bool); picked {
							hasExplicitStyle = true
						}
					}
					if bid, _ := n["batchId"].(string); strings.TrimSpace(bid) != "" {
						hasWork = true
					}
				}
			}
			if !isNovel {
				continue
			}
			if strings.TrimSpace(doc.Name) != "" {
				titles = append(titles, strings.TrimSpace(doc.Name))
			}
			r.canvases = append(r.canvases, struct {
				docID            string
				docName          string
				updatedAt        string
				bookIDs          []string
				titles           []string
				style            string
				hasExplicitStyle bool
				hasWork          bool
				eraSpec          string
				narrativePOV     string
				projectID        string
			}{
				docID:            doc.ID,
				docName:          doc.Name,
				updatedAt:        doc.UpdatedAt,
				bookIDs:          bookIDs,
				titles:           titles,
				style:            firstStr(bibleStyle, bookStyle, dirStyle),
				hasExplicitStyle: hasExplicitStyle,
				hasWork:          hasWork,
				eraSpec:          eraSpec,
				narrativePOV:     pov,
				projectID:        projID,
			})
		}
	}
	if docs, err := s.DB.ListDocs("novel_bible", false); err == nil {
		for _, doc := range docs {
			var b NovelBible
			if json.Unmarshal(doc.Data, &b) != nil {
				continue
			}
			norm := NormalizeNovelBible(&b)
			if norm == nil {
				continue
			}
			r.bibles = append(r.bibles, struct {
				docID     string
				bible     *NovelBible
				updatedAt string
			}{docID: doc.ID, bible: norm, updatedAt: doc.UpdatedAt})
		}
	}
	return r
}

func (r *novelBookHistoryResolver) resolve(bookID, bookTitle string) *NovelBookHistory {
	if r == nil {
		return nil
	}
	bid := strings.TrimSpace(bookID)
	bookKey := normalizeBookMatchKey(bookTitle)
	if bid == "" && bookKey == "" {
		return nil
	}

	hist := &NovelBookHistory{}
	bestStyleTS := ""

	applyStyle := func(st, ts, src string) {
		st = strings.TrimSpace(st)
		if st == "" {
			return
		}
		if hist.Style == "" || (ts != "" && ts >= bestStyleTS) {
			hist.Style = st
			bestStyleTS = ts
			hist.Source = src
			if ts != "" {
				hist.UpdatedAt = ts
			}
		}
	}

	// 1. Match saved NovelProjects
	for _, entry := range r.projects {
		p := entry.proj
		matched := (bid != "" && p.BookID == bid) || bookTitleMatchesCandidate(bookKey, p.Title)
		if !matched {
			continue
		}
		if len(p.Chapters) > hist.ChapterCount {
			hist.ChapterCount = len(p.Chapters)
		}
		if len(p.Chapters) > 0 {
			hist.HasPreviousChapters = true
		}
		if hist.ProjectID == "" {
			hist.ProjectID = p.ID
		}
		if hist.EraSpec == "" && p.EraSpec != "" {
			hist.EraSpec = p.EraSpec
		}
		if hist.NarrativePOV == "" && p.NarrativePOV != "" {
			hist.NarrativePOV = p.NarrativePOV
		}
		applyStyle(firstStr(p.Style, p.Vault.Style), entry.updatedAt, "project")
	}

	// 2. Match saved Canvas documents (even if user hasn't created a formal NovelProject yet!)
	matchedCanvases := 0
	lastCanvasTS := ""
	for _, cv := range r.canvases {
		matched := false
		if bid != "" {
			for _, cbid := range cv.bookIDs {
				if cbid == bid {
					matched = true
					break
				}
			}
		}
		if !matched && bookKey != "" {
			for _, tit := range cv.titles {
				if bookTitleMatchesCandidate(bookKey, tit) {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		matchedCanvases++
		hist.HasPreviousChapters = true
		if cv.updatedAt >= lastCanvasTS {
			lastCanvasTS = cv.updatedAt
			hist.LastCanvasID = cv.docID
			hist.LastCanvasName = cv.docName
		}
		if hist.ProjectID == "" && cv.projectID != "" {
			hist.ProjectID = cv.projectID
		}
		if hist.EraSpec == "" && cv.eraSpec != "" {
			hist.EraSpec = cv.eraSpec
		}
		if hist.NarrativePOV == "" && cv.narrativePOV != "" {
			hist.NarrativePOV = cv.narrativePOV
		}
		if cv.hasWork || cv.hasExplicitStyle || hist.Style == "" {
			applyStyle(cv.style, cv.updatedAt, "canvas")
		}
	}
	if matchedCanvases > hist.ChapterCount {
		hist.ChapterCount = matchedCanvases
	}

	// 3. Match saved NovelBible library entries
	for _, entry := range r.bibles {
		b := entry.bible
		if !bookTitleMatchesCandidate(bookKey, b.Title) {
			continue
		}
		hist.HasPreviousChapters = true
		if hist.ChapterCount == 0 {
			hist.ChapterCount = 1
		}
		if hist.BibleID == "" && entry.docID != "" {
			hist.BibleID = entry.docID
		}
		if hist.EraSpec == "" && b.EraSpec != "" {
			hist.EraSpec = b.EraSpec
		}
		if hist.NarrativePOV == "" && b.NarrativePOV != "" {
			hist.NarrativePOV = b.NarrativePOV
		}
		applyStyle(b.Style, entry.updatedAt, "bible")
	}

	if !hist.HasPreviousChapters && hist.Style == "" {
		return nil
	}
	return hist
}

func summaryBookView(meta NovelBookMeta, hist ...*NovelBookHistory) map[string]any {
	m := map[string]any{
		"id":              meta.ID,
		"title":           meta.Title,
		"fileName":        meta.FileName,
		"totalBytes":      meta.TotalBytes,
		"totalRunes":      meta.TotalRunes,
		"storyStartRune":  meta.StoryStartRune,
		"structureKind":   meta.StructureKind,
		"detectedHeaders": meta.DetectedHeaders,
		"segmentCount":    meta.SegmentCount,
		"createdAt":       meta.CreatedAt,
	}
	if len(hist) > 0 && hist[0] != nil {
		m["history"] = hist[0]
	}
	return m
}

// ---------- HTTP Handlers for Large / Unstructured Novel Books ----------

func (s *Server) canvasNovelBookList(w http.ResponseWriter, r *http.Request) (any, error) {
	entries, err := os.ReadDir(novelBooksRootDir())
	if err != nil {
		return map[string]any{"items": []any{}}, nil
	}
	type item struct {
		meta NovelBookMeta
	}
	var list []item
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if m, mErr := loadNovelBookMeta(e.Name()); mErr == nil {
			list = append(list, item{meta: m})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].meta.CreatedAt > list[j].meta.CreatedAt
	})
	histResolver := s.newNovelBookHistoryResolver()
	var out []map[string]any
	for i, it := range list {
		if i >= 100 {
			break
		}
		out = append(out, summaryBookView(it.meta, histResolver.resolve(it.meta.ID, it.meta.Title)))
	}
	return map[string]any{"items": out}, nil
}

func (s *Server) canvasNovelBookPatch(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	dir := novelBookDir(id)
	if dir == "" {
		return nil, notFound("无效的书源 ID")
	}
	meta, err := loadNovelBookMeta(id)
	if err != nil {
		return nil, err
	}
	var body struct {
		Title string `json:"title"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	nextTitle := strings.TrimSpace(body.Title)
	if nextTitle == "" {
		return nil, bad("书名不能为空")
	}
	meta.Title = nextTitle
	mb, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), mb, 0o644); err != nil {
		return nil, err
	}
	return map[string]any{"book": summaryBookView(meta)}, nil
}

func (s *Server) canvasNovelBookDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	dir := novelBookDir(id)
	if dir == "" {
		return nil, notFound("无效的书源 ID")
	}
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return map[string]any{"ok": true}, nil
		}
		return nil, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) canvasNovelBookImport(w http.ResponseWriter, r *http.Request) (any, error) {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	var (
		title       string
		fileName    string
		rawText     string
		windowRunes = novelDefaultWindowRunes
	)

	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(100 << 20); err != nil {
			return nil, bad("解析上传小说文件失败（最大支持 100MB）：" + err.Error())
		}
		title = strings.TrimSpace(r.FormValue("title"))
		if wStr := strings.TrimSpace(r.FormValue("windowRunes")); wStr != "" {
			if n, nErr := strconv.Atoi(wStr); nErr == nil && n > 0 {
				windowRunes = n
			}
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			return nil, bad("请选择要导入的 .txt 或 .md 小说文件")
		}
		defer f.Close()
		fileName = hdr.Filename
		rawBytes, err := io.ReadAll(io.LimitReader(f, 100<<20))
		if err != nil {
			return nil, err
		}
		if utf8.Valid(rawBytes) {
			rawText = string(rawBytes)
		} else {
			// Replace invalid sequences safely if caller bypassed frontend TextDecoder("gb18030")
			rawText = string(bytes.ToValidUTF8(rawBytes, []byte("")))
		}
	} else {
		var body struct {
			Title       string `json:"title"`
			FileName    string `json:"fileName"`
			Text        string `json:"text"`
			WindowRunes int    `json:"windowRunes"`
		}
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		title = body.Title
		fileName = body.FileName
		rawText = body.Text
		if body.WindowRunes > 0 {
			windowRunes = body.WindowRunes
		}
	}

	meta, err := saveNovelBook(title, fileName, rawText)
	if err != nil {
		return nil, err
	}
	content, err := loadNovelBookContent(meta.ID)
	if err != nil {
		return nil, err
	}
	var initialSlice map[string]any
	if meta.StructureKind == "chapters" && len(meta.Segments) > 0 {
		storySegIdx := findStoryStartSegmentIndex(meta)
		initialSlice = sliceNovelBySegments(meta, content, storySegIdx, storySegIdx)
	} else {
		initialSlice = sliceNovelByRuneWindow(meta, content, meta.StoryStartRune, windowRunes)
	}
	previewSegs := meta.Segments
	if len(previewSegs) > 60 {
		previewSegs = previewSegs[:60]
	}
	hist := s.newNovelBookHistoryResolver().resolve(meta.ID, meta.Title)
	return map[string]any{
		"book":         summaryBookView(meta, hist),
		"segments":     previewSegs,
		"initialSlice": initialSlice,
	}, nil
}

func (s *Server) canvasNovelBookGet(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	meta, err := loadNovelBookMeta(id)
	if err != nil {
		return nil, err
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > 200 {
		limit = 80
	}

	end := minInt(len(meta.Segments), offset+limit)
	var segSlice []NovelSegment
	if offset < len(meta.Segments) {
		segSlice = meta.Segments[offset:end]
	}

	var searchHits []NovelSearchHit
	if q != "" {
		content, cErr := loadNovelBookContent(id)
		if cErr == nil {
			searchHits = searchNovelKeyword(meta, content, q, 40)
		}
	}

	hist := s.newNovelBookHistoryResolver().resolve(meta.ID, meta.Title)
	return map[string]any{
		"book":       summaryBookView(meta, hist),
		"segments":   segSlice,
		"offset":     offset,
		"limit":      limit,
		"total":      len(meta.Segments),
		"query":      q,
		"searchHits": searchHits,
	}, nil
}

func searchNovelKeyword(meta NovelBookMeta, content, query string, maxHits int) []NovelSearchHit {
	q := strings.TrimSpace(query)
	if q == "" || content == "" {
		return nil
	}
	if maxHits <= 0 {
		maxHits = 40
	}
	var hits []NovelSearchHit
	searchFrom := 0
	lastHitByte := -1000

	for len(hits) < maxHits && searchFrom < len(content) {
		rel := strings.Index(content[searchFrom:], q)
		if rel < 0 {
			break
		}
		matchByte := searchFrom + rel
		searchFrom = matchByte + len(q)
		// Coalesce dense occurrences within the same 400-byte paragraph neighborhood.
		if matchByte-lastHitByte < 400 {
			continue
		}
		lastHitByte = matchByte

		// Binary search segment owning matchByte
		segIdx := sort.Search(len(meta.Segments), func(i int) bool {
			return meta.Segments[i].ByteEnd > matchByte
		})
		if segIdx >= len(meta.Segments) {
			segIdx = maxInt(0, len(meta.Segments)-1)
		}
		var runeOff int
		var segTitle string
		if len(meta.Segments) > 0 {
			seg := meta.Segments[segIdx]
			segTitle = seg.Title
			if matchByte >= seg.ByteStart {
				runeOff = seg.RuneStart + utf8.RuneCountInString(content[seg.ByteStart:matchByte])
			}
		} else {
			runeOff = utf8.RuneCountInString(content[:matchByte])
		}

		snipStart := maxInt(0, matchByte-120)
		for snipStart < matchByte && !utf8.RuneStart(content[snipStart]) {
			snipStart++
		}
		snipEnd := minInt(len(content), matchByte+len(q)+160)
		for snipEnd < len(content) && !utf8.RuneStart(content[snipEnd]) {
			snipEnd++
		}
		snippet := strings.Join(strings.Fields(content[snipStart:snipEnd]), " ")
		pct := 0.0
		if meta.TotalRunes > 0 {
			pct = float64(runeOff) * 100.0 / float64(meta.TotalRunes)
		}

		hits = append(hits, NovelSearchHit{
			Index:        len(hits),
			RuneOffset:   runeOff,
			Percent:      pct,
			SegmentIndex: segIdx,
			SegmentTitle: segTitle,
			Snippet:      "…" + snippet + "…",
		})
	}
	return hits
}

func (s *Server) canvasNovelBookSlice(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	meta, err := loadNovelBookMeta(id)
	if err != nil {
		return nil, err
	}
	content, err := loadNovelBookContent(id)
	if err != nil {
		return nil, err
	}

	var req struct {
		Mode         string   `json:"mode"`         // opening | char_window | percent | segments | around_rune
		StartRune    int      `json:"startRune"`    // for char_window
		AroundRune   int      `json:"aroundRune"`   // for keyword search hit
		Percent      *float64 `json:"percent"`      // 0..100
		WindowRunes  int      `json:"windowRunes"`  // 2000..40000
		SegmentStart int      `json:"segmentStart"` // 0-based inclusive
		SegmentEnd   int      `json:"segmentEnd"`   // 0-based inclusive
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}

	win := req.WindowRunes
	if win <= 0 {
		win = novelDefaultWindowRunes
	}
	if win > novelMaxWindowRunes {
		win = novelMaxWindowRunes
	}

	switch strings.ToLower(strings.TrimSpace(req.Mode)) {
	case "opening":
		if meta.StructureKind == "chapters" && len(meta.Segments) > 0 {
			storySegIdx := findStoryStartSegmentIndex(meta)
			return sliceNovelBySegments(meta, content, storySegIdx, storySegIdx), nil
		}
		return sliceNovelByRuneWindow(meta, content, meta.StoryStartRune, win), nil
	case "around_rune":
		// Put search hit ~20% into the window so there is setup context before the climax + full payoff after!
		lead := win / 5
		start := maxInt(0, req.AroundRune-lead)
		return sliceNovelByRuneWindow(meta, content, start, win), nil
	case "percent":
		pct := 0.0
		if req.Percent != nil {
			pct = *req.Percent
		}
		if pct < 0 {
			pct = 0
		}
		if pct > 99.5 {
			pct = 99.5
		}
		start := int(float64(meta.TotalRunes) * pct / 100.0)
		return sliceNovelByRuneWindow(meta, content, start, win), nil
	case "segments":
		return sliceNovelBySegments(meta, content, req.SegmentStart, req.SegmentEnd), nil
	default: // char_window
		return sliceNovelByRuneWindow(meta, content, req.StartRune, win), nil
	}
}

var novelAdNoiseMarkers = []string{
	"手机用户请浏览", "求推荐票", "求月票", "求收藏", "求订阅",
	"笔趣阁", "新笔趣阁", "起点中文网", "纵横中文网", "晋江文学城",
	"最快更新", "无弹窗", "记住本站域名", "请记住本书首发域名",
	"http://", "https://", "www.", "wap.",
}

func detectNovelChapterProofreadWarnings(title, text string) []string {
	var warns []string
	trimmed := strings.TrimSpace(text)
	rc := utf8.RuneCountInString(trimmed)
	if rc == 0 {
		warns = append(warns, "本章正文为空，建议取消勾选或补全正文")
	} else if rc < 260 {
		warns = append(warns, fmt.Sprintf("字数偏少（仅 %d 字），疑似目录页/卷名/请假条", rc))
	} else if rc > 12000 {
		warns = append(warns, fmt.Sprintf("字数偏多（共 %d 字），疑似多章未切分", rc))
	}
	lower := strings.ToLower(trimmed)
	for _, kw := range novelAdNoiseMarkers {
		if strings.Contains(lower, strings.ToLower(kw)) {
			warns = append(warns, "检测到疑似网文广告/外链杂行（可一键清理）")
			break
		}
	}
	return warns
}

// POST /api/canvas/novel/books/{id}/segments/batch-read
// Returns full chapter text, title, rune count, and auto-detected source warnings for
// multiple selected segments so users can proofread before multi-chapter auto-run (#370).
func (s *Server) canvasNovelBookSegmentsBatchRead(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	meta, err := loadNovelBookMeta(id)
	if err != nil {
		return nil, err
	}
	content, err := loadNovelBookContent(id)
	if err != nil {
		return nil, err
	}
	var req struct {
		SegmentIndices []int `json:"segmentIndices"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	var indices []int
	for _, idx := range req.SegmentIndices {
		if idx < 0 || idx >= len(meta.Segments) || seen[idx] {
			continue
		}
		seen[idx] = true
		indices = append(indices, idx)
		if len(indices) >= 30 {
			break
		}
	}
	sort.Ints(indices)
	if len(indices) == 0 && len(meta.Segments) > 0 {
		indices = []int{0}
	}

	type segReadItem struct {
		Index     int      `json:"index"`
		Title     string   `json:"title"`
		Text      string   `json:"text"`
		RuneCount int      `json:"runeCount"`
		Warnings  []string `json:"warnings,omitempty"`
	}
	out := make([]segReadItem, 0, len(indices))
	for _, idx := range indices {
		seg := meta.Segments[idx]
		b0 := maxInt(0, minInt(len(content), seg.ByteStart))
		b1 := maxInt(b0, minInt(len(content), seg.ByteEnd))
		txt := strings.TrimSpace(content[b0:b1])
		rc := utf8.RuneCountInString(txt)
		title := strings.TrimSpace(seg.Title)
		if title == "" {
			title = fmt.Sprintf("第 %d 章", idx+1)
		}
		out = append(out, segReadItem{
			Index:     idx,
			Title:     title,
			Text:      txt,
			RuneCount: rc,
			Warnings:  detectNovelChapterProofreadWarnings(title, txt),
		})
	}
	return map[string]any{
		"bookId":   meta.ID,
		"title":    meta.Title,
		"segments": out,
	}, nil
}

// POST /api/canvas/novel/books/{id}/segments/batch-update
// Safely persists edited chapter titles and text back to content.txt + meta.json on disk,
// recalculating byte/rune offsets for every untouched chapter without data loss (#370).
func (s *Server) canvasNovelBookSegmentsBatchUpdate(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	meta, err := loadNovelBookMeta(id)
	if err != nil {
		return nil, err
	}
	oldContent, err := loadNovelBookContent(id)
	if err != nil {
		return nil, err
	}
	dir := novelBookDir(id)
	if dir == "" {
		return nil, notFound("无效的书源 ID")
	}

	var req struct {
		ProjectID string `json:"projectId"`
		Updates   []struct {
			Index int    `json:"index"`
			Title string `json:"title"`
			Text  string `json:"text"`
		} `json:"updates"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Updates) == 0 {
		return map[string]any{"ok": true, "updatedCount": 0}, nil
	}

	type segEdit struct {
		title string
		text  string
	}
	editByIdx := map[int]segEdit{}
	for _, u := range req.Updates {
		if u.Index < 0 || u.Index >= len(meta.Segments) {
			continue
		}
		cleanTxt := strings.ReplaceAll(strings.ReplaceAll(u.Text, "\r\n", "\n"), "\r", "\n")
		editByIdx[u.Index] = segEdit{
			title: strings.TrimSpace(u.Title),
			text:  strings.TrimSpace(cleanTxt),
		}
	}
	if len(editByIdx) == 0 {
		return map[string]any{"ok": true, "updatedCount": 0}, nil
	}

	var newBuf strings.Builder
	newBuf.Grow(len(oldContent) + 1024)
	prevEnd := 0
	runeCursor := 0
	renamedTitles := map[int]string{}

	for i := range meta.Segments {
		seg := &meta.Segments[i]
		origStart := maxInt(prevEnd, minInt(len(oldContent), seg.ByteStart))
		origEnd := maxInt(origStart, minInt(len(oldContent), seg.ByteEnd))

		if origStart > prevEnd {
			gap := oldContent[prevEnd:origStart]
			newBuf.WriteString(gap)
			runeCursor += utf8.RuneCountInString(gap)
		}

		newByteStart := newBuf.Len()
		newRuneStart := runeCursor

		if ed, ok := editByIdx[i]; ok {
			origSlice := oldContent[origStart:origEnd]
			chunk := ed.text
			if chunk != "" {
				if strings.HasSuffix(origSlice, "\n\n") || (i+1 < len(meta.Segments) && !strings.HasSuffix(chunk, "\n")) {
					chunk += "\n\n"
				} else if strings.HasSuffix(origSlice, "\n") && !strings.HasSuffix(chunk, "\n") {
					chunk += "\n"
				}
			}
			newBuf.WriteString(chunk)
			runeCursor += utf8.RuneCountInString(chunk)
			if ed.title != "" && ed.title != seg.Title {
				seg.Title = ed.title
				renamedTitles[i] = ed.title
			}
			seg.Preview = firstNRunes(strings.Join(strings.Fields(ed.text), " "), 42)
		} else {
			origSlice := oldContent[origStart:origEnd]
			newBuf.WriteString(origSlice)
			runeCursor += utf8.RuneCountInString(origSlice)
		}

		seg.ByteStart = newByteStart
		seg.ByteEnd = newBuf.Len()
		seg.RuneStart = newRuneStart
		seg.RuneCount = runeCursor - newRuneStart
		prevEnd = origEnd
	}
	if prevEnd < len(oldContent) {
		tail := oldContent[prevEnd:]
		newBuf.WriteString(tail)
		runeCursor += utf8.RuneCountInString(tail)
	}

	newContent := newBuf.String()
	meta.TotalBytes = len(newContent)
	meta.TotalRunes = runeCursor

	if err := os.WriteFile(filepath.Join(dir, "content.txt"), []byte(newContent), 0o644); err != nil {
		return nil, err
	}
	mb, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), mb, 0o644); err != nil {
		return nil, err
	}
	saveNovelBookLexicon(meta.ID, BuildNovelBookLexicon(meta, newContent))

	// Sync any edited chapter titles to NovelProject.Chapters ledger if linked
	if len(renamedTitles) > 0 && s.DB != nil {
		pid := strings.TrimSpace(req.ProjectID)
		if pid == "" {
			if found := s.findNovelProjectByBookOrTitle(meta.ID, meta.Title); found != nil {
				pid = found.ID
			}
		}
		if pid != "" {
			if proj, pErr := s.loadNovelProject(pid); pErr == nil && proj != nil {
				modified := false
				for ci := range proj.Chapters {
					ch := &proj.Chapters[ci]
					if ch.SegmentIndex != nil {
						if nt, ok := renamedTitles[*ch.SegmentIndex]; ok && nt != "" {
							ch.Title = nt
							modified = true
						}
					}
				}
				if modified {
					_, _ = s.saveNovelProjectDoc(proj)
				}
			}
		}
	}

	return map[string]any{
		"ok":           true,
		"updatedCount": len(editByIdx),
		"totalRunes":   meta.TotalRunes,
	}, nil
}
