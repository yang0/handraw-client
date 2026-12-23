package server

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yang0/handraw-client/internal/prompt"
)

// The script, not the director's summary, owns the words printed on the page.
// Keep them in reading order, including intentional repetitions.
type novelLettering struct {
	kind, speaker, text string
}

type novelScript struct {
	annotated string
	pages     [][]novelLettering
}

var (
	scriptCue    = regexp.MustCompile(`(?i)^(?:[\[【](画面|旁白|VO|SFX|音效词?|拟声词|对白|台词)[\]】]|(画面|旁白|SFX|音效词?|拟声词|对白|台词)\s*[:：])\s*[:：]?\s*(.*)$`)
	scriptSpeech = regexp.MustCompile(`^([\p{L}\p{N}·_]{1,20})(?:[（(][^）)]*[）)])?\s*[:：]\s*(.+)$`)
	scriptLead   = regexp.MustCompile(`^([\p{L}\p{N}·_]{1,20})[（(]我[；;，,）)]`)
)

type novelScriptLines struct {
	lines             []string
	starts, positions []int
	cues              []novelLettering
	visualRefs        []string
}

func scanNovelScript(source string) novelScriptLines {
	if !strings.ContainsAny(source, "[【：:") {
		return novelScriptLines{}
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
			case "对白", "台词":
				cue.kind, cue.text = "对白气泡", line
			default:
				cue.kind, cue.text = "音效字", line
			}
		}
		if cue.kind == "" || cue.kind == "对白气泡" {
			if m := scriptSpeech.FindStringSubmatch(line); m != nil {
				switch m[1] {
				case "人物", "角色", "场景", "地点", "时间", "环境", "镜头", "动作", "标题", "道具", "提示", "字幕", "转场", "造型", "人物设定", "场次", "画面文字", "连续性", "OS":
					continue
				}
				cue = novelLettering{"对白气泡", m[1], strings.TrimSpace(m[2])}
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
		return novelScriptLines{}
	}
	return novelScriptLines{lines: lines, starts: starts, positions: positions, cues: cues, visualRefs: visualRefs}
}

func parseNovelScript(source string, count int) novelScript {
	if count < 1 || count > 20 {
		return novelScript{}
	}
	sc := scanNovelScript(source)
	if len(sc.cues) == 0 {
		return novelScript{}
	}
	// Only expand sparse legacy scripts when there is space. Existing boards
	// with one page per explicit shot keep their original lettering assignment.
	if count > len(sc.starts) && len(sc.starts) > 0 {
		sc = sc.planningBeats()
	}
	lines, starts, positions, cues := sc.lines, sc.starts, sc.positions, sc.cues
	if len(starts) == 0 {
		starts = positions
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
	annotated := strings.Join(lines, "\n")
	if len(sc.visualRefs) > 0 {
		annotated = "【旧稿备选动作，未绑定页码，仅在口播讲到对应事件时参考】\n" + strings.Join(sc.visualRefs, "\n") + "\n【按以下逐页口播重新判断时空】\n" + annotated
	}
	return novelScript{annotated, pages}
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
	text, _, _ := sc.lettering(BatchSlidePlan{Index: index}, true, true)
	return text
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
		case "对白气泡":
			sl.OnScreenDialogues = append(sl.OnScreenDialogues, SlideOnScreenDialogue{
				CharacterName: cue.speaker, CharacterID: ids[strings.ToLower(cue.speaker)], Line: cue.text,
			})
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

func (sc novelScript) lettering(sl BatchSlidePlan, narration, bubble bool) (string, bool, bool) {
	if prompt.HasExplicitNoTextIntent(slideUnifiedTheme(sl)) {
		return "", false, false
	}
	var cues []novelLettering
	if len(sc.pages) > 0 {
		if sl.Index < 0 || sl.Index >= len(sc.pages) {
			return "", narration, bubble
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
		if (cue.kind == "旁白框" && !narration) || (cue.kind != "旁白框" && !bubble) {
			continue
		}
		label := cue.kind
		if label == "旁白框" {
			label = "旁白"
		}
		if cue.speaker != "" {
			label += "（指向" + cue.speaker + "）"
		}
		text := strings.TrimSpace(cue.text)
		if cue.kind == "音效字" {
			if i := strings.IndexAny(text, "（("); i > 0 {
				text = strings.TrimSpace(text[:i])
			}
		}
		if text != "" {
			hasNarration = hasNarration || cue.kind == "旁白框"
			hasBubble = hasBubble || cue.kind != "旁白框"
			if len(sc.pages) > 0 && cue.kind == "旁白框" {
				out = append(out, text)
			} else {
				out = append(out, label+"：「"+text+"」")
			}
		}
	}
	if len(out) == 0 {
		if len(sc.pages) > 0 {
			return "【本页为无字剧情画面】只画动作与环境，不添加旁白、气泡、音效字或标题。", false, false
		}
		return "", narration, bubble
	}
	if len(sc.pages) > 0 {
		return strings.Join(out, "\n"), hasNarration, hasBubble
	}
	return "画面可服务于旁白做适当增改。\n图文一体，文字参与构图。\n【本页必须画出的文字】按阅读顺序逐条原样写入画面，保留标点，不省略、不改写、不另编标题或文案。只印每条最外层「」内的原文，不印标签、说话人名或外层引号。对白用尾端指向说话人的气泡；音效字紧贴发声动作。文字清晰，不遮挡脸和关键物件。\n" + strings.Join(out, "\n"), narration, bubble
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
		return text, "", true, narr, bub
	}
	if len(sc.pages) > 0 {
		theme = sc.visualTheme(sl.Index, slideUnifiedTheme(sl))
	}
	return theme, text, false, narr, bub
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
