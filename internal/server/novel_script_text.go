package server

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/prompt"
)

const (
	ScriptFormatPromo    = "promo_script"
	ScriptFormatMD       = "script_md"
	ScriptFormatTriangle = "script_triangle"
	ScriptFormatProse    = "prose"
)

// The script, not the director's summary, owns the words printed on the page.
// Keep them in reading order, including intentional repetitions.
type novelLettering struct {
	kind, speaker, text string
}

type novelScript struct {
	format      string
	annotated   string
	pages       [][]novelLettering
	pageVisuals []string
}

func (sc novelScript) Format() string {
	return firstStr(sc.format, ScriptFormatProse)
}

func (sc novelScript) IsStructured() bool {
	return len(sc.pages) > 0
}

func (sc novelScript) HasVisualStaging() bool {
	return sc.format == ScriptFormatMD || sc.format == ScriptFormatTriangle
}

func (sc novelScript) PageVisual(index int) string {
	if index < 0 || index >= len(sc.pageVisuals) {
		return ""
	}
	return sc.pageVisuals[index]
}

var (
	scriptCue              = regexp.MustCompile(`(?i)^(?:[\[【](画面|旁白|VO|OS|SFX|音效词?|拟声词|对白|台词|字幕|画面文字)[\]】]|(画面|旁白|SFX|音效词?|拟声词|对白|台词)\s*[:：])\s*[:：]?\s*(.*)$`)
	scriptSpeech           = regexp.MustCompile(`^([\p{L}\p{N}·_]{1,20})(?:[（(][^）)]*[）)])?\s*[:：]\s*(.+)$`)
	scriptSpeechWithAction = regexp.MustCompile(`^([\p{L}\p{N}·_]{1,20})(?:[（(]([^）)]*)[）)])?\s*[:：]\s*(.+)$`)
	scriptBulletPrefix     = regexp.MustCompile(`^(?:[-*•·+]\s+|>\s+)`)
	scriptBoldSpeaker      = regexp.MustCompile(`^(?:\*\*|__|[*_])([^*_\n]+?)(?:\*\*|__|[*_])(\s*(?:[（(][^）)]*[）)])?\s*[:：]\s*.*)$`)
	scriptBoldWithColon    = regexp.MustCompile(`^(?:\*\*|__|[*_])([^*_\n]+?[:：])(?:\*\*|__|[*_])\s*(.*)$`)
	scriptLead             = regexp.MustCompile(`^([\p{L}\p{N}·_]{1,20})[（(]我[；;，,）)]`)
	scriptMDScene          = regexp.MustCompile(`(?i)^##\s*(?:场|EP\s*\d)`)
	scriptMDTag            = regexp.MustCompile(`(?i)^[\[【](OS|VO|SFX|画面文字|连续性|转场)[\]】]\s*[:：]?\s*(.*)$`)
	scriptTriangleScene    = regexp.MustCompile(`^\d+-\d+\s+\S+\s+(?:内|外|内外)(?:\s|$)`)
	scriptTriangleOS       = regexp.MustCompile(`^([\p{L}\p{N}·_]{1,20}?)\s*[Oo][Ss]\s*[:：]\s*(.+)$`)
	scriptTriangleCue      = regexp.MustCompile(`^【(音效|字幕|闪回|切至)】\s*[:：]?\s*(.*)$`)
	scriptPromoVisual      = regexp.MustCompile(`^(?:[\[【]画面[\]】]|画面\s*[:：])`)
	scriptPromoMarker      = regexp.MustCompile(`^(?:[\[【](画面|旁白)[\]】]|(画面|旁白)\s*[:：])`)
)

type novelScriptLines struct {
	format            string
	lines             []string
	starts, positions []int
	cues              []novelLettering
	visualRefs        []string
	visualPos         []int
	visualTexts       []string
	scenePos          []int
	sceneTexts        []string
}

func (sc novelScriptLines) Format() string {
	return firstStr(sc.format, ScriptFormatProse)
}

func isReservedScriptSpeaker(name string) bool {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "", "人物", "角色", "场景", "地点", "时间", "环境", "镜头", "动作", "标题", "道具", "提示", "字幕", "转场", "造型", "人物设定", "场次", "画面文字", "连续性", "OS", "VO", "SFX":
		return true
	}
	allDigits := true
	for _, r := range name {
		if !unicode.IsDigit(r) {
			allDigits = false
			break
		}
	}
	return allDigits
}

// stripScriptMarkdownSpeakerWrappers removes leading Markdown list bullets,
// blockquotes, and bold/italic emphasis around a speaker prefix ("**林遥**：",
// "- 林遥：", "* **林遥**（压低声音）：") so dialogue lines parse as cues (#980).
func stripScriptMarkdownSpeakerWrappers(text string) string {
	s := strings.TrimSpace(text)
	for {
		next := scriptBulletPrefix.ReplaceAllString(s, "")
		if next == s {
			break
		}
		s = strings.TrimSpace(next)
	}
	if m := scriptBoldWithColon.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[1]) + strings.TrimSpace(m[2])
	} else if m := scriptBoldSpeaker.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[1]) + m[2]
	}
	return strings.TrimSpace(s)
}

func parseScriptSpeakerPrefix(text string, maxRunes int) (speaker, action, body string, ok bool) {
	cleaned := stripScriptMarkdownSpeakerWrappers(text)
	m := scriptSpeechWithAction.FindStringSubmatch(cleaned)
	if m == nil {
		return "", "", "", false
	}
	spk := strings.TrimSpace(m[1])
	if isReservedScriptSpeaker(spk) {
		return "", "", "", false
	}
	if maxRunes > 0 && utf8.RuneCountInString(spk) > maxRunes {
		return "", "", "", false
	}
	body = strings.TrimSpace(m[3])
	if body == "" {
		return "", "", "", false
	}
	return spk, strings.TrimSpace(m[2]), body, true
}

func detectScriptLeadFromCastLine(rest string) string {
	for _, entry := range splitTopLevelCastEntries(rest) {
		if m := scriptLead.FindStringSubmatch(strings.TrimSpace(entry)); m != nil {
			return m[1]
		}
	}
	return ""
}

// detectNovelScriptFormat classifies a chapter manuscript into one of the four
// canonical Novel Studio formats: promo_script, script_md, script_triangle, or prose.
func detectNovelScriptFormat(source string) string {
	if strings.TrimSpace(source) == "" {
		return ScriptFormatProse
	}
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	var (
		hasPromoVisual   bool
		hasPromoTag      bool
		hasTriangleScene bool
		hasTriangleAct   bool
		hasTriangleOS    bool
		hasTriangleCue   bool
		hasMDScene       bool
		hasMDOnlyTag     bool
		hasCastLine      bool
		hasBracketCue    bool
		dialogueCount    int
	)
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "---HANDOFF---" {
			break
		}
		if line == "" {
			continue
		}
		if scriptPromoVisual.MatchString(line) {
			hasPromoVisual = true
		}
		if scriptPromoMarker.MatchString(line) {
			hasPromoTag = true
		}
		if scriptTriangleScene.MatchString(line) {
			hasTriangleScene = true
		}
		if strings.HasPrefix(line, "△") || strings.HasPrefix(line, "▲") {
			hasTriangleAct = true
		}
		if m := scriptTriangleOS.FindStringSubmatch(line); m != nil && !isReservedScriptSpeaker(m[1]) {
			hasTriangleOS = true
		}
		if scriptTriangleCue.MatchString(line) {
			hasTriangleCue = true
		}
		if scriptMDScene.MatchString(line) {
			hasMDScene = true
		}
		if m := scriptMDTag.FindStringSubmatch(line); m != nil {
			tag := strings.ToUpper(m[1])
			if tag == "OS" || tag == "VO" || tag == "画面文字" || tag == "连续性" || tag == "转场" {
				hasMDOnlyTag = true
			}
			if tag == "VO" || tag == "SFX" {
				hasBracketCue = true
			}
		}
		if scriptCue.MatchString(line) {
			hasBracketCue = true
		}
		if strings.HasPrefix(line, "人物：") || strings.HasPrefix(line, "人物:") {
			hasCastLine = true
			continue
		}
		if _, _, _, ok := parseScriptSpeakerPrefix(line, 0); ok {
			dialogueCount++
		}
	}
	switch {
	case hasPromoVisual:
		return ScriptFormatPromo
	case hasTriangleScene || hasTriangleAct || hasTriangleOS || (hasTriangleCue && dialogueCount >= 1):
		return ScriptFormatTriangle
	case hasPromoTag:
		return ScriptFormatPromo
	case hasMDOnlyTag || (hasMDScene && (dialogueCount >= 1 || hasCastLine || hasBracketCue)) || (hasCastLine && dialogueCount >= 2):
		return ScriptFormatMD
	case hasBracketCue:
		return ScriptFormatPromo
	default:
		return ScriptFormatProse
	}
}

func scanNovelScript(source string) novelScriptLines {
	format := detectNovelScriptFormat(source)
	switch format {
	case ScriptFormatPromo:
		return scanPromoScript(source)
	case ScriptFormatMD:
		return scanScriptMD(source)
	case ScriptFormatTriangle:
		return scanScriptTriangle(source)
	default:
		return novelScriptLines{format: ScriptFormatProse}
	}
}

func scanPromoScript(source string) novelScriptLines {
	if !strings.ContainsAny(source, "[【：:") {
		return novelScriptLines{format: ScriptFormatProse}
	}
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	var starts []int
	var cues []novelLettering
	var positions []int
	var lead string
	var visualRefs []string
	joinList := false
	tagged := false
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "---HANDOFF---" {
			break
		}
		if m := scriptLead.FindStringSubmatch(line); m != nil {
			lead = m[1]
			continue
		}
		if strings.HasPrefix(line, "人物：") || strings.HasPrefix(line, "人物:") {
			rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "人物："), "人物:"))
			if l := detectScriptLeadFromCastLine(rest); l != "" {
				lead = l
			}
			continue
		}
		var cue novelLettering
		if m := scriptCue.FindStringSubmatch(line); m != nil {
			tagged = true
			line = strings.TrimSpace(m[3])
			switch strings.ToUpper(firstStr(m[1], m[2])) {
			case "画面":
				if isLegacyPromoFiller(line) {
					// An old direction could summarize an entire sequence. Keep it
					// available as reference without binding it to the first beat.
					if len(starts) > 0 {
						at := starts[len(starts)-1]
						if lines[at] != "" {
							visualRefs = append(visualRefs, lines[at])
							lines[at] = ""
						}
					}
					lines[i] = ""
					joinList = len(cues) > 0 && strings.HasSuffix(cues[len(cues)-1].text, "、")
					continue
				}
				joinList = false
				starts = append(starts, i)
				continue
			case "旁白", "VO":
				cue.kind, cue.text = "旁白框", line
			case "OS":
				if spk, _, txt, ok := parseScriptSpeakerPrefix(line, 12); ok {
					if spk == "我" && lead != "" {
						spk = lead
					}
					cue = novelLettering{"画外音", spk, txt}
				} else {
					cue = novelLettering{"画外音", "", line}
				}
			case "对白", "台词":
				cue.kind, cue.text = "对白气泡", line
			case "字幕":
				cue.kind, cue.text = "字幕", line
			case "画面文字":
				cue.kind, cue.text = "画面文字", line
			default:
				cue.kind, cue.text = "音效字", line
			}
		}
		if cue.kind == "" || cue.kind == "对白气泡" {
			if spk, _, body, ok := parseScriptSpeakerPrefix(line, 0); ok {
				cue = novelLettering{"对白气泡", spk, body}
				if cue.speaker == "我" && lead != "" {
					cue.speaker = lead
				}
			}
		}
		if cue.text != "" {
			if joinList {
				joinList = false
				prev := len(cues) - 1
				if cue.kind != "音效字" && cue.kind == cues[prev].kind && cue.speaker == cues[prev].speaker {
					cues[prev].text += cue.text
					lines[positions[prev]] = strings.TrimSpace(lines[positions[prev]]) + cue.text
					lines[i] = ""
					continue
				}
			}
			cues = append(cues, cue)
			positions = append(positions, i)
		}
	}
	if !tagged {
		return novelScriptLines{format: ScriptFormatProse}
	}
	return novelScriptLines{format: ScriptFormatPromo, lines: lines, starts: starts, positions: positions, cues: cues, visualRefs: visualRefs}
}

func scanScriptMD(source string) novelScriptLines {
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	sc := novelScriptLines{format: ScriptFormatMD, lines: lines}
	var lead string
	resolveLead := func(spk string) string {
		if spk == "我" && lead != "" {
			return lead
		}
		return spk
	}
	inCastBlock := false
	needShot := true
	seenCueInShot := false
	addVisual := func(idx int, text string, canStartShot bool) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if canStartShot && (needShot || seenCueInShot) {
			sc.starts = append(sc.starts, idx)
			needShot = false
			seenCueInShot = false
		}
		sc.visualPos = append(sc.visualPos, idx)
		sc.visualTexts = append(sc.visualTexts, text)
	}
	addCue := func(idx int, cue novelLettering) {
		if strings.TrimSpace(cue.text) == "" {
			return
		}
		if needShot {
			sc.starts = append(sc.starts, idx)
			needShot = false
		}
		seenCueInShot = true
		sc.cues = append(sc.cues, cue)
		sc.positions = append(sc.positions, idx)
	}

	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "---HANDOFF---" {
			break
		}
		if line == "" {
			inCastBlock = false
			continue
		}
		if strings.HasPrefix(line, "# ") {
			inCastBlock = false
			continue
		}
		if strings.HasPrefix(line, "## ") {
			inCastBlock = false
			hdr := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			if hdr != "" {
				sc.scenePos = append(sc.scenePos, i)
				sc.sceneTexts = append(sc.sceneTexts, hdr)
			}
			needShot = true
			seenCueInShot = false
			continue
		}
		if line == "人物：" || line == "人物:" {
			inCastBlock = true
			continue
		}
		if strings.HasPrefix(line, "人物：") || strings.HasPrefix(line, "人物:") {
			inCastBlock = false
			rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "人物："), "人物:"))
			if l := detectScriptLeadFromCastLine(rest); l != "" {
				lead = l
			}
			continue
		}
		if inCastBlock {
			if m := scriptLead.FindStringSubmatch(line); m != nil {
				lead = m[1]
				continue
			}
			if !strings.HasPrefix(line, "[") && !strings.HasPrefix(line, "场景") && !strings.ContainsAny(line, "。！？") {
				continue
			}
			inCastBlock = false
		}
		if strings.HasPrefix(line, "场景：") || strings.HasPrefix(line, "场景:") {
			rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "场景："), "场景:"))
			addVisual(i, rest, false)
			continue
		}
		if strings.HasPrefix(line, "[场景]") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "[场景]"))
			addVisual(i, rest, false)
			continue
		}
		if m := scriptMDTag.FindStringSubmatch(line); m != nil {
			tag := strings.ToUpper(m[1])
			rest := strings.TrimSpace(m[2])
			switch tag {
			case "OS":
				if spk, act, txt, ok := parseScriptSpeakerPrefix(rest, 12); ok {
					if act != "" {
						addVisual(i, spk+"（"+act+"）", false)
					}
					addCue(i, novelLettering{kind: "画外音", speaker: resolveLead(spk), text: txt})
				} else if rest != "" {
					addCue(i, novelLettering{kind: "画外音", text: rest})
				}
			case "VO":
				if spk, act, txt, ok := parseScriptSpeakerPrefix(rest, 8); ok {
					if act != "" {
						addVisual(i, spk+"（"+act+"）", false)
					}
					addCue(i, novelLettering{kind: "心声", speaker: resolveLead(spk), text: txt})
				} else if rest != "" {
					addCue(i, novelLettering{kind: "旁白框", text: rest})
				}
			case "SFX":
				if rest != "" {
					addCue(i, novelLettering{kind: "音效字", text: rest})
				}
			case "画面文字":
				if rest != "" {
					addCue(i, novelLettering{kind: "画面文字", text: rest})
				}
			case "连续性":
				if rest != "" {
					addVisual(i, "连续性："+rest, false)
				}
			case "转场":
				if rest != "" {
					addVisual(i, "转场："+rest, false)
				}
				needShot = true
				seenCueInShot = false
			}
			continue
		}
		if m := scriptCue.FindStringSubmatch(line); m != nil {
			rest := strings.TrimSpace(m[3])
			switch strings.ToUpper(firstStr(m[1], m[2])) {
			case "画面":
				addVisual(i, rest, true)
			case "旁白":
				addCue(i, novelLettering{kind: "旁白框", text: rest})
			case "VO":
				if spk, act, txt, ok := parseScriptSpeakerPrefix(rest, 8); ok {
					if act != "" {
						addVisual(i, spk+"（"+act+"）", false)
					}
					addCue(i, novelLettering{kind: "心声", speaker: resolveLead(spk), text: txt})
				} else if rest != "" {
					addCue(i, novelLettering{kind: "旁白框", text: rest})
				}
			case "OS":
				if spk, act, txt, ok := parseScriptSpeakerPrefix(rest, 12); ok {
					if act != "" {
						addVisual(i, spk+"（"+act+"）", false)
					}
					addCue(i, novelLettering{kind: "画外音", speaker: resolveLead(spk), text: txt})
				} else if rest != "" {
					addCue(i, novelLettering{kind: "画外音", text: rest})
				}
			case "字幕":
				if rest != "" {
					addCue(i, novelLettering{kind: "字幕", text: rest})
				}
			case "画面文字":
				if rest != "" {
					addCue(i, novelLettering{kind: "画面文字", text: rest})
				}
			case "对白", "台词":
				if spk, act, txt, ok := parseScriptSpeakerPrefix(rest, 0); ok {
					if act != "" {
						addVisual(i, spk+"（"+act+"）", false)
					}
					addCue(i, novelLettering{kind: "对白气泡", speaker: resolveLead(spk), text: txt})
				} else {
					addCue(i, novelLettering{kind: "对白气泡", text: rest})
				}
			default:
				addCue(i, novelLettering{kind: "音效字", text: rest})
			}
			continue
		}
		if spk, act, txt, ok := parseScriptSpeakerPrefix(line, 0); ok {
			if act != "" {
				addVisual(i, spk+"（"+act+"）", false)
			}
			addCue(i, novelLettering{kind: "对白气泡", speaker: resolveLead(spk), text: txt})
			continue
		}
		// Bare visible action line.
		addVisual(i, line, true)
	}
	return sc
}

func scanScriptTriangle(source string) novelScriptLines {
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	sc := novelScriptLines{format: ScriptFormatTriangle, lines: lines}
	var lead string
	resolveLead := func(spk string) string {
		if spk == "我" && lead != "" {
			return lead
		}
		return spk
	}
	inCastBlock := false
	needShot := true
	seenCueInShot := false
	addVisual := func(idx int, text string, canStartShot bool) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if canStartShot && (needShot || seenCueInShot) {
			sc.starts = append(sc.starts, idx)
			needShot = false
			seenCueInShot = false
		}
		sc.visualPos = append(sc.visualPos, idx)
		sc.visualTexts = append(sc.visualTexts, text)
	}
	addCue := func(idx int, cue novelLettering) {
		if strings.TrimSpace(cue.text) == "" {
			return
		}
		if needShot {
			sc.starts = append(sc.starts, idx)
			needShot = false
		}
		seenCueInShot = true
		sc.cues = append(sc.cues, cue)
		sc.positions = append(sc.positions, idx)
	}

	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "---HANDOFF---" {
			break
		}
		if line == "" {
			inCastBlock = false
			continue
		}
		if strings.HasPrefix(line, "# ") {
			inCastBlock = false
			continue
		}
		if scriptTriangleScene.MatchString(line) || strings.HasPrefix(line, "## ") {
			inCastBlock = false
			hdr := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			sc.scenePos = append(sc.scenePos, i)
			sc.sceneTexts = append(sc.sceneTexts, hdr)
			needShot = true
			seenCueInShot = false
			continue
		}
		if line == "人物：" || line == "人物:" {
			inCastBlock = true
			continue
		}
		if strings.HasPrefix(line, "人物：") || strings.HasPrefix(line, "人物:") {
			inCastBlock = false
			rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "人物："), "人物:"))
			if l := detectScriptLeadFromCastLine(rest); l != "" {
				lead = l
			}
			continue
		}
		if inCastBlock {
			if m := scriptLead.FindStringSubmatch(line); m != nil {
				lead = m[1]
				continue
			}
			if !strings.HasPrefix(line, "△") && !strings.HasPrefix(line, "▲") && !strings.HasPrefix(line, "【") && !strings.ContainsAny(line, "。！？") {
				continue
			}
			inCastBlock = false
		}
		if strings.HasPrefix(line, "△") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "△"))
			addVisual(i, rest, true)
			continue
		}
		if strings.HasPrefix(line, "▲") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "▲"))
			addVisual(i, rest, true)
			continue
		}
		if m := scriptTriangleCue.FindStringSubmatch(line); m != nil {
			tag, rest := m[1], strings.TrimSpace(m[2])
			switch tag {
			case "音效":
				if rest != "" {
					addCue(i, novelLettering{kind: "音效字", text: rest})
				}
			case "字幕":
				if rest != "" {
					addCue(i, novelLettering{kind: "字幕", text: rest})
				}
			case "闪回", "切至":
				if rest != "" {
					addVisual(i, tag+"："+rest, false)
				} else {
					addVisual(i, tag, false)
				}
				needShot = true
				seenCueInShot = false
			}
			continue
		}
		if m := scriptCue.FindStringSubmatch(line); m != nil {
			rest := strings.TrimSpace(m[3])
			switch strings.ToUpper(firstStr(m[1], m[2])) {
			case "画面":
				addVisual(i, rest, true)
			case "旁白":
				addCue(i, novelLettering{kind: "旁白框", text: rest})
			case "VO":
				if spk, act, txt, ok := parseScriptSpeakerPrefix(rest, 8); ok {
					if act != "" {
						addVisual(i, spk+"（"+act+"）", false)
					}
					addCue(i, novelLettering{kind: "心声", speaker: resolveLead(spk), text: txt})
				} else if rest != "" {
					addCue(i, novelLettering{kind: "旁白框", text: rest})
				}
			case "OS":
				if spk, act, txt, ok := parseScriptSpeakerPrefix(rest, 12); ok {
					if act != "" {
						addVisual(i, spk+"（"+act+"）", false)
					}
					addCue(i, novelLettering{kind: "画外音", speaker: resolveLead(spk), text: txt})
				} else if rest != "" {
					addCue(i, novelLettering{kind: "画外音", text: rest})
				}
			case "字幕":
				if rest != "" {
					addCue(i, novelLettering{kind: "字幕", text: rest})
				}
			case "画面文字":
				if rest != "" {
					addCue(i, novelLettering{kind: "画面文字", text: rest})
				}
			case "对白", "台词":
				if spk, act, txt, ok := parseScriptSpeakerPrefix(rest, 0); ok {
					if act != "" {
						addVisual(i, spk+"（"+act+"）", false)
					}
					addCue(i, novelLettering{kind: "对白气泡", speaker: resolveLead(spk), text: txt})
				} else if rest != "" {
					addCue(i, novelLettering{kind: "对白气泡", text: rest})
				}
			default:
				if rest != "" {
					addCue(i, novelLettering{kind: "音效字", text: rest})
				}
			}
			continue
		}
		if m := scriptTriangleOS.FindStringSubmatch(stripScriptMarkdownSpeakerWrappers(line)); m != nil && !isReservedScriptSpeaker(m[1]) {
			spk := resolveLead(strings.TrimSpace(m[1]))
			txt := strings.TrimSpace(m[2])
			addCue(i, novelLettering{kind: "心声", speaker: spk, text: txt})
			continue
		}
		if spk, act, txt, ok := parseScriptSpeakerPrefix(line, 0); ok {
			if act != "" {
				addVisual(i, spk+"（"+act+"）", false)
			}
			addCue(i, novelLettering{kind: "对白气泡", speaker: resolveLead(spk), text: txt})
			continue
		}
		// Any remaining non-empty stage note in triangle script.
		addVisual(i, line, false)
	}
	return sc
}

func parseNovelScript(source string, count int) novelScript {
	if count < 1 || count > 60 {
		return novelScript{format: detectNovelScriptFormat(source)}
	}
	sc := scanNovelScript(source)
	if sc.format == ScriptFormatProse {
		return novelScript{format: ScriptFormatProse}
	}
	if sc.format == ScriptFormatPromo && len(sc.cues) == 0 {
		return novelScript{format: ScriptFormatProse}
	}
	if len(sc.cues) == 0 && len(sc.visualTexts) == 0 {
		return novelScript{format: sc.format}
	}
	// Only expand sparse legacy scripts when there is space. Existing boards
	// with one page per explicit shot keep their original lettering assignment.
	if count > len(sc.starts) && len(sc.starts) > 0 {
		sc = sc.planningBeats()
	}
	lines, starts, positions, cues := sc.lines, sc.starts, sc.positions, sc.cues
	if len(starts) == 0 {
		if len(positions) > 0 {
			starts = positions
		} else {
			starts = sc.visualPos
		}
	}
	// Group adjacent shots when the user chooses fewer pages. Extra pages
	// can expand an action without printing the same words a second time.
	pages := make([][]novelLettering, count)
	pageFor := func(shot int) int { return shot * count / len(starts) }
	for i, start := range starts {
		lines[start] = fmt.Sprintf("〔P%d〕%s", pageFor(i)+1, lines[start])
	}
	shot := 0
	for i, cue := range cues {
		for shot+1 < len(starts) && positions[i] >= starts[shot+1] {
			shot++
		}
		page := pageFor(shot)
		pages[page] = append(pages[page], cue)
	}
	var pageVisuals []string
	if sc.format == ScriptFormatMD || sc.format == ScriptFormatTriangle {
		pageVisuals = buildScriptPageVisuals(sc, starts, count, pageFor)
	}
	annotated := strings.Join(lines, "\n")
	if len(sc.visualRefs) > 0 {
		annotated = "【旧稿备选动作，未绑定页码，仅在口播讲到对应事件时参考】\n" + strings.Join(sc.visualRefs, "\n") + "\n【按以下逐页口播重新判断时空】\n" + annotated
	}
	return novelScript{format: sc.format, annotated: annotated, pages: pages, pageVisuals: pageVisuals}
}

func buildScriptPageVisuals(sc novelScriptLines, starts []int, count int, pageFor func(int) int) []string {
	out := make([]string, count)
	if len(starts) == 0 {
		return out
	}
	pageParts := make([][]string, count)
	pageFirstLine := make([]int, count)
	for i := range pageFirstLine {
		pageFirstLine[i] = -1
	}
	for sIdx, lineIdx := range starts {
		p := pageFor(sIdx)
		if pageFirstLine[p] < 0 {
			pageFirstLine[p] = lineIdx
		}
	}
	// Map each visual line to its owning shot -> page.
	shot := 0
	for i, vPos := range sc.visualPos {
		for shot+1 < len(starts) && vPos >= starts[shot+1] {
			shot++
		}
		p := pageFor(shot)
		pageParts[p] = appendUniqueStrings(pageParts[p], sc.visualTexts[i])
	}
	// Prepend the active scene heading for each page so every page carries time/place context.
	activeSceneAt := func(lineIdx int) string {
		scene := ""
		for i, sPos := range sc.scenePos {
			if sPos <= lineIdx {
				scene = sc.sceneTexts[i]
			} else {
				break
			}
		}
		return scene
	}
	for p := 0; p < count; p++ {
		var parts []string
		if pageFirstLine[p] >= 0 {
			if scene := activeSceneAt(pageFirstLine[p]); scene != "" {
				parts = append(parts, "场景："+scene)
			}
		}
		for _, v := range pageParts[p] {
			parts = appendUniqueStrings(parts, v)
		}
		out[p] = strings.Join(parts, "；")
	}
	// Inherit nearest scene/visual context for expanded silent pages.
	for p := 0; p < count; p++ {
		if out[p] != "" {
			continue
		}
		for d := 1; d < count; d++ {
			if p-d >= 0 && out[p-d] != "" {
				out[p] = out[p-d]
				break
			}
			if p+d < count && out[p+d] != "" {
				out[p] = out[p+d]
				break
			}
		}
	}
	return out
}

// The rewrite editor can still offer staging notes for the manuscript.
const novelSpokenVisualGuide = `【画面必须服务于旁白和对白】
逐镜读完本段全部旁白和对白，再选择能让读者看懂这段话的具体瞬间。旁白讲事件，就画事件发生的动作、物件变化或结果。旁白讲心理，就用原作有依据的表情或行为表现。只有对白时，画清谁在对谁说、这句话想达到什么目的，以及能看见的动作或反应。人物只在话中被提及，不代表本人在场。
同镜有旁白和对白时，既要表现旁白里的事件，也要让对白的意图看得出来。例如旁白说退件、对白说超时，画办事员指向时钟并推回申请材料，不能只画大厅或只画时钟。若两者是先后发生的不同动作，就在语义停顿处分镜，保持原有顺序。
逐镜自检：这幅画具体帮助读者理解哪一句话？若只能烘托气氛、重复上一镜或提前揭示后文，就换成服务于本段的画面。保留口播，不为迁就构图改词、删句或添加新剧情。`

const novelScriptPlanGuide = `以本段口播为准，按〔P页码〕依次安排图型和关联资产。旁白、对白和音效字已由程序逐字保留，禁止增删、改写、另编配字。仅返回页签、图型和资产编号，不写 theme 或画面描述，不设计动作、镜头或构图。每个分镜必须至少安排 1 位角色出场，严禁完全无人空镜；若原稿本段偏环境描写或过渡旁白，优先挂载当前视角主角、说话人或紧邻分镜的在场角色。每个需要出镜的角色必须填写 characterIds（至少1个，按本段实际在场人数填写，不设上限）并绑定已有角色造型参考图。每个有明确空间地点的镜头必须填写 sceneId；有场景参考图就绑定图片，没有场景图片也必须保留 sceneId，后续会把场景文字直接拼入生图提示词，不得因此阻止制作漫画。道具只有在后续分镜会重复出现、承担剧情识别或连续性作用时才建立并填写 propIds，一次性普通物件不要建资产。`

// The planner selects layout and assets. The application owns each page's
// words, including when a model supplies an unrelated legacy theme.
func (sc novelScript) planningText() string {
	var out strings.Builder
	for i := range sc.pages {
		fmt.Fprintf(&out, "〔P%d〕%s\n", i+1, sc.pageTopic(i))
	}
	return out.String()
}

func (sc novelScript) pageTopic(index int) string {
	if sc.HasVisualStaging() {
		visual := sc.PageVisual(index)
		if len(sc.pages[index]) == 0 {
			if visual != "" {
				return "【画面】" + visual
			}
		} else {
			text := sc.rawPageLines(index)
			if visual != "" && text != "" {
				return "【画面】" + visual + "\n" + text
			}
			if text != "" {
				return text
			}
			if visual != "" {
				return "【画面】" + visual
			}
		}
	}
	if len(sc.pages[index]) == 0 {
		// Expanded silent beats need story context but no duplicate lettering.
		for n := 1; n < len(sc.pages); n++ {
			for _, j := range []int{index - n, index + n} {
				if j >= 0 && j < len(sc.pages) && len(sc.pages[j]) > 0 {
					return "无字过渡，剧情背景：" + sc.pageTopic(j)
				}
			}
		}
	}
	return sc.rawPageLines(index)
}

// rawPageLines renders concise script lines for planning/UI slide titles without
// repeating the image-model lettering directive boilerplate on every page.
func (sc novelScript) rawPageLines(index int) string {
	lines, _, _ := sc.formatCueLines(BatchSlidePlan{Index: index}, true, true, true)
	return strings.Join(lines, "\n")
}

// Keep the existing audio/editor metadata consistent with the script even
// when a model elides a line or invents its own dialogue during replanning.
func (sc novelScript) bindSlide(sl *BatchSlidePlan, index int, ids map[string]string) {
	if len(sc.pages) == 0 {
		return
	}
	sl.OnScreenDialogues, sl.OnScreenSFX, sl.OnScreenKeywords = nil, nil, nil
	for _, cue := range sc.pages[index] {
		switch cue.kind {
		case "对白气泡", "画外音":
			sl.OnScreenDialogues = append(sl.OnScreenDialogues, SlideOnScreenDialogue{
				CharacterName: cue.speaker, CharacterID: ids[strings.ToLower(cue.speaker)], Line: cue.text,
			})
		case "心声":
			if cue.speaker != "" {
				sl.OnScreenDialogues = append(sl.OnScreenDialogues, SlideOnScreenDialogue{
					CharacterName: cue.speaker, CharacterID: ids[strings.ToLower(cue.speaker)], Line: cue.text,
				})
			}
		case "音效字":
			sl.OnScreenSFX = append(sl.OnScreenSFX, cue.text)
		}
	}
}

// Used for preview and actual generation, including existing saved storyboards.
type novelPageCopy struct {
	Source string         `json:"source"`
	Count  int            `json:"count"`
	Slide  BatchSlidePlan `json:"slide"`
}

func (page novelPageCopy) instruction(narration, bubble bool) (string, bool, bool) {
	return page.script().lettering(page.Slide, narration, bubble)
}

func (page novelPageCopy) script() novelScript {
	return parseNovelScript(page.Source, page.Count)
}

const orderedComicLetteringGuide = "【本页必须画出的文字】按阅读顺序逐条原样写入画面，保留标点，不省略、不改写、不另编标题或文案。只印每条最外层「」内的原文，不印标签、说话人名或外层引号。对白必须画入尾端指向说话人的白色漫画气泡；旁白、画面文字与字幕放入清晰旁白框；音效字紧贴发声动作。文字清晰工整，不遮挡人物面部和关键物件。"

func (sc novelScript) formatCueLines(sl BatchSlidePlan, narration, bubble, plainNarration bool) ([]string, bool, bool) {
	var cues []novelLettering
	if len(sc.pages) > 0 {
		if sl.Index < 0 || sl.Index >= len(sc.pages) {
			return nil, narration, bubble
		}
		cues = sc.pages[sl.Index]
	} else {
		for _, d := range sl.OnScreenDialogues {
			cues = append(cues, novelLettering{"对白气泡", d.CharacterName, d.Line})
		}
		for _, fx := range sl.OnScreenSFX {
			cues = append(cues, novelLettering{"音效字", "", fx})
		}
	}
	var out []string
	var hasNarration, hasBubble bool
	for _, cue := range cues {
		isNarration := cue.kind == "旁白框" || cue.kind == "心声" || cue.kind == "画面文字" || cue.kind == "字幕"
		if (isNarration && !narration) || (!isNarration && !bubble) {
			continue
		}
		label := cue.kind
		switch cue.kind {
		case "旁白框":
			label = "旁白"
		case "画面文字":
			label = "画面文字"
		case "字幕":
			label = "字幕"
		case "心声":
			label = "内心独白"
			if cue.speaker != "" {
				label += "（" + cue.speaker + "）"
			}
		case "画外音":
			label = "画外音"
			if cue.speaker != "" {
				label += "（" + cue.speaker + "）"
			}
		default:
			if cue.speaker != "" {
				label += "（指向" + cue.speaker + "）"
			}
		}
		text := strings.TrimSpace(cue.text)
		if cue.kind == "音效字" {
			if i := strings.IndexAny(text, "（("); i > 0 {
				text = strings.TrimSpace(text[:i])
			}
		}
		if text != "" {
			hasNarration = hasNarration || isNarration
			hasBubble = hasBubble || !isNarration
			if plainNarration && len(sc.pages) > 0 && cue.kind == "旁白框" {
				out = append(out, text)
			} else {
				out = append(out, label+"：「"+text+"」")
			}
		}
	}
	return out, hasNarration, hasBubble
}

func (sc novelScript) lettering(sl BatchSlidePlan, narration, bubble bool) (string, bool, bool) {
	if prompt.HasExplicitNoTextIntent(slideUnifiedTheme(sl)) {
		return "", false, false
	}
	out, hasNarration, hasBubble := sc.formatCueLines(sl, narration, bubble, false)
	if len(out) == 0 {
		if len(sc.pages) > 0 {
			return "【本页为无字剧情画面】只画动作与环境，不添加旁白、气泡、音效字或标题。", false, false
		}
		return "", narration, bubble
	}
	if len(sc.pages) > 0 {
		return orderedComicLetteringGuide + "\n" + strings.Join(out, "\n"), hasNarration, hasBubble
	}
	return "画面可服务于旁白做适当增改。\n图文一体，文字参与构图。\n" + orderedComicLetteringGuide + "\n" + strings.Join(out, "\n"), narration, bubble
}

// Separate printable text from visual-only fallbacks. Preview and submission
// must make the same choice, independent of how the slide was originally planned.
func (sc novelScript) composition(sl BatchSlidePlan, theme string, narration, bubble bool) (subject, extra string, ordered, narr, bub bool) {
	// New plans mirror the script, but legacy themes may be visual summaries.
	// Only an explicit review edit should override the script's printable text.
	if edited := slideUnifiedTheme(sl); sl.ThemeEdited && edited != "" {
		if prompt.HasExplicitNoTextIntent(edited) || (!narration && !bubble) {
			return edited, "", false, false, false
		}
		return edited, "", true, narration, bubble
	}
	text, narr, bub := sc.lettering(sl, narration, bubble)
	if len(sc.pages) > 0 && (narr || bub) && text != "" {
		visualExtra := ""
		if sc.HasVisualStaging() {
			visualExtra = sc.mainVisual(sl.Index)
		}
		return text, visualExtra, true, narr, bub
	}
	if len(sc.pages) > 0 {
		theme = sc.visualTheme(sl.Index, slideUnifiedTheme(sl))
	}
	return theme, text, false, narr, bub
}

// splitTopLevelCastEntries splits a single-line cast list (e.g. "林遥（黑长直、针织衫）、办事员")
// without breaking on separators inside parentheses.
func splitTopLevelCastEntries(s string) []string {
	var out []string
	depth := 0
	start := 0
	for i, r := range s {
		switch r {
		case '（', '(':
			depth++
		case '）', ')':
			if depth > 0 {
				depth--
			}
		case '、', '；', ';', '，', ',':
			if depth == 0 {
				if part := strings.TrimSpace(s[start:i]); part != "" {
					out = append(out, part)
				}
				start = i + utf8.RuneLen(r)
			}
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

// Reference indices must follow the resolved attachments, including when
// a retry swaps a reference. Keep descriptions out of the printable text.
func comicReferenceKeys(refs []RunRefMeta) string {
	var keys []string
	for i, ref := range refs {
		if name := firstStr(ref.Label, ref.Role); name != "" {
			keys = append(keys, fmt.Sprintf("图%d=%s", i+1, strings.Join(strings.Fields(name), " ")))
		}
	}
	return strings.Join(keys, "、")
}

func withComicReferences(raw, keys string) string {
	const marker = "【参考图对应】"
	if before, after, ok := strings.Cut(raw, marker); ok && (before == "" || strings.HasSuffix(before, "\n\n")) {
		if _, rest, found := strings.Cut(after, "\n\n"); found {
			raw = before + rest
		}
	}
	if keys == "" {
		return raw
	}
	line := marker + keys + "\n\n"
	if before, after, ok := strings.Cut(raw, "\n\n主题："); ok {
		return before + "\n\n" + line + "主题：" + after
	}
	return line + raw
}

// Auto copywriting is independent of the explicitly scripted lettering.
// The generic graphic-text suffix asks the model to invent titles and slogans.
func novelGraphicMode(autoCopy bool) string {
	if autoCopy {
		return "graphic-text"
	}
	return "pure-image"
}

func slideSeriesContext(b *XHSBatchDoc, it BatchTopicItem, index int) string {
	if NormalizeWorkflowKind(b.WorkflowKind) == WorkflowKindNovelPromo {
		// The generic series hint calls P1 a title poster and the last page a
		// summary. Neither is appropriate for a continuous comic.
		return ""
	}
	return buildSlideSeriesContext(it, index)
}
