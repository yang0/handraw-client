package server

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const promoShotRunes = 25

func promoShotTarget(n int) int {
	return max(1, (n+promoShotRunes/2)/promoShotRunes)
}

// A cut is a byte offset in a cue's spoken text, never in its label or SFX.
type promoPause struct {
	cue, offset, spoken, penalty int
}

// Balance each original shot separately. Prefer turns and sentence ends, then
// clause boundaries. Never force a break inside a word to hit an exact quota.
func promoCuts(cues []novelLettering) []promoPause {
	var pauses []promoPause
	total := 0
	for i, cue := range cues {
		if cue.kind == "音效字" {
			continue
		}
		if total > 0 {
			pauses = append(pauses, promoPause{i, 0, total, 0})
		}
		penalty := -1
		for off, r := range cue.text {
			switch {
			case unicode.IsLetter(r) || unicode.IsNumber(r):
				if penalty >= 0 {
					pauses = append(pauses, promoPause{i, off, total, penalty})
				}
				total++
				penalty = -1
			case strings.ContainsRune("。！？!?；;…", r):
				penalty = 1
			case r == '，' && penalty < 0:
				penalty = 4
			case strings.ContainsRune(",.", r) && (off+1 == len(cue.text) || cue.text[off+1] < '0' || cue.text[off+1] > '9'):
				penalty = 4
			}
		}
	}
	if total <= 34 {
		return nil
	}
	var cuts []promoPause
	prev := 0
	for total-prev > 34 {
		left := total - prev
		remaining := max(2, promoShotTarget(left))
		target := prev + (left+remaining/2)/remaining
		best, score := -1, total+10
		for j, p := range pauses {
			if p.spoken-prev < 10 || total-p.spoken < 10 {
				continue
			}
			if p.spoken > target+score {
				break
			}
			cost := max(target-p.spoken, p.spoken-target) + p.penalty
			if cost < score {
				best, score = j, cost
			}
		}
		if best < 0 {
			break
		}
		prev = pauses[best].spoken
		cuts = append(cuts, pauses[best])
		pauses = pauses[best+1:]
	}
	return cuts
}

func (sc novelScriptLines) spokenRunes() int {
	n := 0
	for _, cue := range sc.cues {
		if cue.kind != "旁白框" && cue.kind != "对白气泡" && cue.kind != "心声" && cue.kind != "画外音" {
			continue
		}
		for _, r := range cue.text {
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				n++
			}
		}
	}
	return n
}

func (sc novelScriptLines) draftLength(source string) int {
	if len(sc.lines) == 0 || sc.format == ScriptFormatProse {
		return utf8.RuneCountInString(strings.TrimSpace(source))
	}
	n := sc.spokenRunes()
	if sc.format == ScriptFormatMD || sc.format == ScriptFormatTriangle {
		for _, v := range sc.visualTexts {
			for _, r := range v {
				if unicode.IsLetter(r) || unicode.IsNumber(r) {
					n++
				}
			}
		}
	}
	return n
}

// A legacy draft is left on disk as written. Suggest the same shot count that
// the planner will use if the user makes a new comic from it.
func (sc novelScriptLines) comicPages() int {
	if sc.format == ScriptFormatProse {
		return 0
	}
	if len(sc.starts) == 0 {
		if (sc.format == ScriptFormatMD || sc.format == ScriptFormatTriangle) && len(sc.cues) > 0 {
			return min(20, max(1, len(promoCuts(sc.cues))+1))
		}
		return 0
	}
	return min(20, len(sc.starts)+len(sc.extraCuts()))
}

func (sc novelScriptLines) extraCuts() []promoPause {
	var cuts []promoPause
	begin := 0
	for i := range sc.starts {
		end := begin
		for end < len(sc.cues) && (i+1 == len(sc.starts) || sc.positions[end] < sc.starts[i+1]) {
			end++
		}
		for _, cut := range promoCuts(sc.cues[begin:end]) {
			cut.cue += begin
			cuts = append(cuts, cut)
		}
		begin = end
	}
	return cuts
}

// Split only the planner's copy of the spoken tracks. An extra beat starts
// directly on a cue; only the writer can supply an actual visual direction.
func (sc novelScriptLines) planningBeats() novelScriptLines {
	cuts := sc.extraCuts()
	if len(cuts) == 0 {
		return sc
	}
	result := novelScriptLines{
		format:     sc.format,
		visualRefs: sc.visualRefs,
	}
	shot, cue, vis, scn := 0, 0, 0, 0
	for i, raw := range sc.lines {
		newLineIdx := len(result.lines)
		for vis < len(sc.visualPos) && sc.visualPos[vis] == i {
			result.visualPos = append(result.visualPos, newLineIdx)
			result.visualTexts = append(result.visualTexts, sc.visualTexts[vis])
			vis++
		}
		for scn < len(sc.scenePos) && sc.scenePos[scn] == i {
			result.scenePos = append(result.scenePos, newLineIdx)
			result.sceneTexts = append(result.sceneTexts, sc.sceneTexts[scn])
			scn++
		}
		if shot < len(sc.starts) && sc.starts[shot] == i {
			result.starts = append(result.starts, newLineIdx)
			shot++
		}
		if cue >= len(sc.positions) || sc.positions[cue] != i {
			result.lines = append(result.lines, raw)
			continue
		}
		c := sc.cues[cue]
		prefix := strings.TrimSuffix(strings.TrimSpace(raw), c.text)
		from := 0
		emit := func(end int) {
			part := c
			part.text = strings.TrimSpace(c.text[from:end])
			result.positions = append(result.positions, len(result.lines))
			result.lines = append(result.lines, prefix+part.text)
			result.cues = append(result.cues, part)
			from = end
		}
		for len(cuts) > 0 && cuts[0].cue == cue {
			if cuts[0].offset > from {
				emit(cuts[0].offset)
			}
			result.starts = append(result.starts, len(result.lines))
			cuts = cuts[1:]
		}
		emit(len(c.text))
		cue++
	}
	return result
}

// Older builds inserted these exact stock directions between fragments of
// speech. They carry no scene information. Never erase a user-written shot
// merely because it starts with the same word.
func isLegacyPromoFiller(direction string) bool {
	return direction == "续镜，随本段旁白推进动作，突出此刻发生的变化。" ||
		direction == "续镜，随本段旁白转向现场人物的反应或关键物件的变化。" ||
		(strings.HasPrefix(direction, "续镜，突出") && strings.HasSuffix(direction, "说出这句话时的神情与动作。"))
}
