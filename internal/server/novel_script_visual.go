package server

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yang0/handraw-client/internal/prompt"
)

// A narrator dating a memory by their age need not appear in it. Keep the
// original sentence intact for lettering and audio; strip only the time
// qualifier when deriving the visual subject.
const narratorAge = `(?:那年|当时|彼时)?我?(?:才|刚满|刚|只有|年仅|不过)?[零一二两三四五六七八九十百〇0-9]+岁`

var (
	ageBeforeEvent = regexp.MustCompile(`^` + narratorAge + `(?:那年|时|的时候)?[，,。]\s*`)
	ageAfterEvent  = regexp.MustCompile(`(?:的?那年|时)?[，,。]\s*` + narratorAge + `$`)
)

func narrationFocus(text string) string {
	line := strings.Trim(strings.TrimSpace(text), "，,。！？!?；;")
	focus := ageBeforeEvent.ReplaceAllString(line, "")
	focus = ageAfterEvent.ReplaceAllString(focus, "")
	return firstStr(focus, line)
}

const scriptEventGuide = `先从本页旁白里找出事件主体、关键动作及直接后果，让读者遮住文字仍能看懂发生了什么。连续动作可用同页小格接续，不能只画事后的神情或空景。第一人称是讲述口吻，“我几岁”只是时间线索，不代表叙述者在场。回忆直接画事发现场。旧画面、相邻镜头和资产表只提供相符的细节，不能取代本页事件。没有对应资产时直接描述当事人，未出镜的角色和不符的场景 ID 留空。`

// Keep speech separate: a character mentioning an event in dialogue does
// not move the camera away from the speaker.
func pageNarration(cues []novelLettering) string {
	var events []string
	for _, cue := range cues {
		if cue.kind == "旁白框" {
			if focus := narrationFocus(cue.text); focus != "" {
				events = append(events, focus)
			}
		}
	}
	if actions := eventDirections(cues, ""); len(actions) > 0 {
		events = append(events, "动作细节："+strings.Join(actions, "，"))
	}
	return strings.Join(events, "；")
}

func (sc novelScript) visualBrief(index int) string {
	var lines []string
	for i, cues := range sc.pages {
		if index >= 0 && i != index {
			continue
		}
		if event := pageNarration(cues); event != "" {
			lines = append(lines, fmt.Sprintf("P%d 必画事件｜%s", i+1, event))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n【按页核对主画面，以下内容仅供构图】\n" + strings.Join(lines, "\n") + "\n"
}

const eventMarker = "【本页主画面，勿印成字】"

// Put the beat in the subject itself, even in silent mode and when redrawing
// a board saved before event-first planning. Do not mutate the editable slide.
func (sc novelScript) mainVisual(index int) string {
	if index < 0 || index >= len(sc.pages) {
		return ""
	}
	event := pageNarration(sc.pages[index])
	if event == "" {
		return ""
	}
	return eventMarker + event + "。直接画出事件主体、动作与后果，连续动作可分格。心理活动用神态动作表达。回忆画事发现场，不因第一人称或年龄说明加入讲述者。只按配字要求印字。"
}

func (sc novelScript) visualTheme(index int, theme string) string {
	main := sc.mainVisual(index)
	if main == "" || strings.HasPrefix(theme, eventMarker) {
		return theme
	}
	// Old boards can describe a completely different scene. Only omit the
	// conflicting description for a single unambiguous action beat, never
	// on a mixed page where the other details may belong to another shot.
	cues := sc.pages[index]
	if len(cues) == 1 {
		if missing := eventDirections(cues, theme); len(missing) > 0 && len(missing) == len(eventDirections(cues, "")) {
			if prompt.HasExplicitNoTextIntent(theme) {
				main += "无字画面，不添加任何文字。"
			}
			return main
		}
	}
	return main + "\n【分镜细节，与主画面冲突时舍弃】" + theme
}

// Concrete actions with easily confused before/after shots. Use positive,
// visible evidence (including paraphrases), never a similarity threshold
// against the whole narration: dialogue, thoughts and metaphors need latitude.
var visualActions = []struct {
	source, evidence *regexp.Regexp
	direction        string
}{
	{regexp.MustCompile(`坠马|摔下马背|从马背上摔下`), regexp.MustCompile(`(?:马|鞍).{0,15}[摔坠落掀跌甩翻滚倒]|[摔坠落掀跌甩翻滚倒].{0,15}(?:马|鞍)|离鞍`), "骑者失衡脱离马鞍，身体摔向地面"},
	{regexp.MustCompile(`被.{0,6}踩死|踩踏而死|践踏致死`), regexp.MustCompile(`踩|践踏|踏[中向过在下上落]|蹄.{0,10}[落压碾践踏砸]|蹄下`), "交代倒地者和踩踏动作的空间关系，避免血腥特写"},
	{regexp.MustCompile(`失足落水|跌入河中|掉进河里`), regexp.MustCompile(`[水河江湖潭浪溅涟漪]`), "人物失足跌进水中，水花溅起"},
	{regexp.MustCompile(`破门而入|撞开.{0,3}门闯入`), regexp.MustCompile(`门|扉`), "门扇被撞开，闯入者冲过门槛"},
}

var indirectEvent = regexp.MustCompile(`没能|没有|未曾|未能|不曾|并未|并没|免于|避免|生怕|险些|差点|差一点|几乎|倘若|如果|要是|假如|万一|以为|担心|害怕|不会|并非|不是|否认|谣言|听说|据说|仿佛|好像|比喻|[“「]`)

func eventDirections(cues []novelLettering, theme string) []string {
	var out []string
	for _, action := range visualActions {
		if theme != "" && action.evidence.MatchString(theme) {
			continue
		}
		for _, cue := range cues {
			if cue.kind == "旁白框" && action.source.MatchString(cue.text) && !indirectEvent.MatchString(cue.text) {
				out = append(out, action.direction)
				break
			}
		}
	}
	return out
}

func (sc novelScript) missingVisuals(slides []BatchSlidePlan, start int) string {
	var missing []string
	for i, sl := range slides {
		idx := start + i
		if idx >= len(sc.pages) {
			break
		}
		if actions := eventDirections(sc.pages[idx], sl.Theme); len(actions) > 0 {
			missing = append(missing, fmt.Sprintf("第%d页需画出%s", idx+1, strings.Join(actions, "，")))
		}
	}
	return strings.Join(missing, "；")
}
