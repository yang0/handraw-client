package prompt

import (
	"regexp"
	"strings"
)

// subjectTermsZh lists concrete subjects, clothing, props, animals and places
// that must not leak into a style's reusable visual-language traits.
var subjectTermsZh = []string{
	"女孩", "女生", "少女", "女性", "女人", "男生", "男孩", "少年", "男性", "男人",
	"老人", "老奶奶", "老爷爷", "小孩", "婴儿", "宇航员", "模特", "人物穿搭",
	"长裙", "短裙", "连衣裙", "旗袍", "西装", "牛仔裤", "卫衣", "风衣", "帽子", "眼镜",
	"短发", "长发", "马尾", "卷发", "回眸", "微笑", "奔跑", "站立", "坐着",
	"咖啡杯", "雨伞", "书包", "手机", "自行车", "猫咪", "小狗", "小猫", "兔子",
	"花田", "向日葵", "樱花树", "咖啡馆", "教室", "办公室", "海边", "雪山", "湖泊", "森林",
}

var subjectTermsEn = []string{
	"girl", "woman", "women", "female", "boy", "man", "men", "male", "teenager", "elderly",
	"astronaut", "dress", "skirt", "qipao", "suit", "jeans", "hoodie", "umbrella",
	"coffee cup", "short hair", "long hair", "ponytail", "cat", "dog", "bunny",
	"flower field", "sunflower", "cafe", "coffee shop", "classroom", "office", "beach", "mountain",
}

var subjectEnRe = compileEnSubjects()

func compileEnSubjects() []*regexp.Regexp {
	out := make([]*regexp.Regexp, 0, len(subjectTermsEn))
	for _, term := range subjectTermsEn {
		out = append(out, regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(term)+`\b`))
	}
	return out
}

// CheckTraitViolations returns concrete subject/scene tokens found in style traits.
// An empty slice means the traits describe pure visual language.
func CheckTraitViolations(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	seen := map[string]bool{}
	var hits []string
	add := func(tok string) {
		key := strings.ToLower(tok)
		if !seen[key] {
			seen[key] = true
			hits = append(hits, tok)
		}
	}
	for _, w := range subjectTermsZh {
		if strings.Contains(text, w) {
			add(w)
		}
	}
	for i, re := range subjectEnRe {
		if re.MatchString(text) {
			add(subjectTermsEn[i])
		}
	}
	return hits
}

var styleBiasClausesZh = []string{
	"礼帽长裙", "礼帽", "长裙", "短裙", "连衣裙", "旗袍", "婚纱", "晚礼服",
	"女性肖像", "女性情绪", "女性杂志", "女性漫画", "少女漫画", "少女杂志",
	"复古少女", "阿富汗少女", "现代女性", "女性", "少女", "女孩", "女人", "女子", "淑女", "贵妇", "美女",
	"胡须大叔", "大叔", "宠物鸭子", "大头蓬松卷发", "生活日常画室",
}

var styleBiasNameEnRe = regexp.MustCompile(`(?i)\b(?:female|woman|women|girl|girls|gentlewoman|fashion|edwardian|victorian|lady|ladies)\b`)

// StyleHasSubjectBias reports whether a style's name or raw traits carry explicit
// gender or garment/fashion cues that could hijack the user's subject (e.g.
// drawing a Victorian woman in a dress when the theme asks for a male engineer, #289).
func StyleHasSubjectBias(genName, rawTraits string) bool {
	if styleBiasNameEnRe.MatchString(genName) {
		return true
	}
	for _, tok := range styleBiasClausesZh {
		if strings.Contains(rawTraits, tok) {
			return true
		}
	}
	return false
}

// SanitizeStyleTraitsForSubject strips concrete gender/garment-silhouette clauses
// from style traits while preserving all visual-language strokes, colors, lighting,
// and material textures (#289).
func SanitizeStyleTraitsForSubject(traits string) (string, bool) {
	raw := strings.TrimSpace(traits)
	if raw == "" {
		return "", false
	}
	hasBias := false
	for _, tok := range styleBiasClausesZh {
		if strings.Contains(raw, tok) {
			hasBias = true
			break
		}
	}
	if !hasBias {
		return raw, false
	}

	containsBias := func(s string) bool {
		for _, tok := range styleBiasClausesZh {
			if strings.Contains(s, tok) {
				return true
			}
		}
		return false
	}

	// Process sentence by sentence (；/。), then clause by clause (、/，), dropping only
	// contaminated clauses (or the contaminated half of "A与B" clauses).
	var sentences []string
	var cur strings.Builder
	var seps []rune
	for _, r := range raw {
		if r == '。' || r == '；' || r == ';' {
			sentences = append(sentences, cur.String())
			seps = append(seps, r)
			cur.Reset()
		} else {
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		sentences = append(sentences, cur.String())
		seps = append(seps, 0)
	}

	var out strings.Builder
	stripped := false
	for si, sent := range sentences {
		trimmedSent := strings.TrimSpace(sent)
		if trimmedSent == "" {
			continue
		}
		if !containsBias(trimmedSent) {
			out.WriteString(trimmedSent)
			if seps[si] != 0 {
				out.WriteRune(seps[si])
			}
			continue
		}

		// Split sentence into clauses preserving 、 / ， separators.
		type part struct {
			text string
			sep  rune
		}
		var parts []part
		var cb strings.Builder
		for _, r := range trimmedSent {
			if r == '、' || r == '，' || r == ',' {
				parts = append(parts, part{text: strings.TrimSpace(cb.String()), sep: r})
				cb.Reset()
			} else {
				cb.WriteRune(r)
			}
		}
		if cb.Len() > 0 {
			parts = append(parts, part{text: strings.TrimSpace(cb.String()), sep: 0})
		}

		var kept []part
		for _, p := range parts {
			if p.text == "" {
				continue
			}
			if !containsBias(p.text) {
				kept = append(kept, p)
				continue
			}
			stripped = true
			// If clause is "X与Y" or "X和Y" where only one side is contaminated (e.g.
			// "冷艳魅惑的女性肖像与黄金时代动画胶片质感"), keep the clean side.
			cleanedHalf := ""
			for _, conj := range []string{"与", "和"} {
				if a, b, ok := strings.Cut(p.text, conj); ok {
					aClean := !containsBias(a) && strings.TrimSpace(a) != ""
					bClean := !containsBias(b) && strings.TrimSpace(b) != ""
					if aClean && !bClean {
						cleanedHalf = strings.TrimSpace(a)
						break
					}
					if bClean && !aClean {
						cleanedHalf = strings.TrimSpace(b)
						break
					}
				}
			}
			if cleanedHalf != "" {
				kept = append(kept, part{text: cleanedHalf, sep: p.sep})
			}
		}
		if len(kept) == 0 {
			continue
		}
		for ki, kp := range kept {
			out.WriteString(kp.text)
			if ki < len(kept)-1 {
				if kp.sep != 0 {
					out.WriteRune(kp.sep)
				} else {
					out.WriteRune('、')
				}
			}
		}
		if seps[si] != 0 {
			out.WriteRune(seps[si])
		}
	}
	res := strings.TrimSpace(out.String())
	return res, stripped
}
