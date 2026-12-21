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
			case strings.ContainsRune("，、：—", r) && penalty < 0:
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

func pacePromoScript(source string) string {
	return scanNovelScript(source).pacedText(source)
}

func (sc novelScriptLines) draftLength(source string) int {
	if len(sc.lines) == 0 {
		return utf8.RuneCountInString(strings.TrimSpace(source))
	}
	n := 0
	for _, cue := range sc.cues {
		if cue.kind != "旁白框" && cue.kind != "对白气泡" {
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

// A legacy draft is left on disk as written. Suggest the same shot count that
// the planner will use if the user makes a new comic from it.
func (sc novelScriptLines) comicPages() int {
	if len(sc.starts) == 0 {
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

// When the writer missed a cut, leave the actual action design to the comic
// planner. Avoid inventing plot facts or paraphrasing words that must be read.
func (sc novelScriptLines) pacedText(source string) string {
	cuts := sc.extraCuts()
	if len(cuts) == 0 {
		return source
	}
	for i := 0; i < len(cuts); {
		idx := cuts[i].cue
		line, cue := sc.positions[idx], sc.cues[idx]
		raw := sc.lines[line]
		start := strings.LastIndex(raw, cue.text)
		if start < 0 {
			return source
		}
		var out strings.Builder
		from := 0
		for ; i < len(cuts) && cuts[i].cue == idx; i++ {
			off := cuts[i].offset
			if off > 0 {
				out.WriteString(raw[from : start+off])
				out.WriteByte('\n')
				from = start + off
			}
			focus := "随本段旁白推进动作，突出此刻发生的变化。"
			if cue.speaker != "" {
				focus = "突出" + cue.speaker + "说出这句话时的神情与动作。"
			} else if i%2 == 1 {
				focus = "随本段旁白转向现场人物的反应或关键物件的变化。"
			}
			out.WriteString("[画面] 续镜，" + focus + "\n")
			if off > 0 {
				out.WriteString(raw[:start])
			}
		}
		out.WriteString(raw[from:])
		sc.lines[line] = out.String()
	}
	return strings.Join(sc.lines, "\n")
}
