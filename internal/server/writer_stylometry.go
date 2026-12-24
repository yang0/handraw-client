package server

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// WriterStyleMetrics holds deterministic, zero-hallucination quantitative
// stylometry extracted directly from sample prose (#879).
type WriterStyleMetrics struct {
	CharCount          int      `json:"charCount"`
	SentenceCount      int      `json:"sentenceCount"`
	ParagraphCount     int      `json:"paragraphCount"`
	AvgSentenceLen     float64  `json:"avgSentenceLen"`
	ShortSentenceRatio float64  `json:"shortSentenceRatio"` // fraction of sentences <= 15 chars
	AvgParagraphLen    float64  `json:"avgParagraphLen"`
	QuestionRatio      float64  `json:"questionRatio"`    // fraction of sentences with ? / ？
	ExclamationRatio   float64  `json:"exclamationRatio"` // fraction of sentences with ! / ！
	FirstPersonRatio   float64  `json:"firstPersonRatio"` // relative share of 我/咱们/本人
	SecondPersonRatio  float64  `json:"secondPersonRatio"` // relative share of 你/你们/大家
	NumberDensity      float64  `json:"numberDensity"`    // digits/numbers per 100 chars
	VoiceLabel         string   `json:"voiceLabel,omitempty"`
	RhythmLabel        string   `json:"rhythmLabel,omitempty"`
	TopTransitions     []string `json:"topTransitions,omitempty"`
	AISlopHits         []string `json:"aiSlopHits,omitempty"`
}

var (
	reWriterMarkdownStrip = regexp.MustCompile("(?m)^```[\\s\\S]*?^```|^#{1,6}\\s+|!\\[[^\\]]*\\]\\([^)]*\\)|\\[([^\\]]+)\\]\\([^)]*\\)|`[^`]+`|\\*\\*|__|~~")
	reWriterDigits        = regexp.MustCompile(`\d+(?:\.\d+)?%?`)
)

var writerAISlopPhrases = []string{
	"值得注意的是",
	"值得一提的是",
	"总而言之",
	"综上所述",
	"不仅如此",
	"是一把双刃剑",
	"随着时代的",
	"在这个快节奏",
	"不可否认",
	"毋庸置疑",
	"归根结底",
	"显而易见",
	"不难发现",
	"换言之",
	"赋能",
	"抓手",
	"闭环",
	"底层逻辑",
	"降维打击",
	"让我们一起",
	"希望这篇文章对你有帮助",
}

var writerTransitionCandidates = []string{
	"但是", "但", "不过", "其实", "说白了", "换句话说", "结果", "后来",
	"所以", "因为", "比如", "举个例子", "问题是", "关键在于", "更重要的是",
	"然而", "于是", "反过来", "话说回来", "再看", "事实上",
}

func cleanTextForStylometry(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	// Remove YAML frontmatter if present
	if strings.HasPrefix(s, "---\n") {
		if idx := strings.Index(s[4:], "\n---"); idx >= 0 {
			s = s[4+idx+4:]
		}
	}
	s = reWriterMarkdownStrip.ReplaceAllString(s, "$1")
	return strings.TrimSpace(s)
}

func countMeaningfulRunes(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		n++
	}
	return n
}

func splitStylometrySentences(text string) []string {
	var out []string
	var cur strings.Builder
	for _, r := range text {
		cur.WriteRune(r)
		switch r {
		case '。', '！', '？', '!', '?', '；', ';', '\n':
			seg := strings.TrimSpace(cur.String())
			if countMeaningfulRunes(seg) >= 2 {
				out = append(out, seg)
			}
			cur.Reset()
		}
	}
	if tail := strings.TrimSpace(cur.String()); countMeaningfulRunes(tail) >= 2 {
		out = append(out, tail)
	}
	return out
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// ComputeWriterStylometry computes deterministic quantitative prose metrics from raw text (#879).
func ComputeWriterStylometry(raw string) WriterStyleMetrics {
	clean := cleanTextForStylometry(raw)
	if clean == "" {
		return WriterStyleMetrics{}
	}

	rawParas := strings.Split(clean, "\n")
	var paras []string
	for _, p := range rawParas {
		p = strings.TrimSpace(p)
		if countMeaningfulRunes(p) >= 2 {
			paras = append(paras, p)
		}
	}
	sentences := splitStylometrySentences(clean)

	charCount := countMeaningfulRunes(clean)
	sentCount := len(sentences)
	paraCount := len(paras)
	if sentCount == 0 && charCount > 0 {
		sentCount = 1
		sentences = []string{clean}
	}
	if paraCount == 0 && charCount > 0 {
		paraCount = 1
	}

	shortCnt := 0
	qCnt := 0
	exCnt := 0
	totalSentChars := 0
	for _, s := range sentences {
		n := countMeaningfulRunes(s)
		totalSentChars += n
		if n <= 15 {
			shortCnt++
		}
		if strings.ContainsAny(s, "?？") {
			qCnt++
		}
		if strings.ContainsAny(s, "!！") {
			exCnt++
		}
	}

	firstCnt := strings.Count(clean, "我") + strings.Count(clean, "咱们")
	secondCnt := strings.Count(clean, "你") + strings.Count(clean, "大家")
	thirdCnt := strings.Count(clean, "他") + strings.Count(clean, "她") + strings.Count(clean, "它")
	pronounTotal := firstCnt + secondCnt + thirdCnt
	var firstRatio, secondRatio float64
	if pronounTotal > 0 {
		firstRatio = round2(float64(firstCnt) / float64(pronounTotal))
		secondRatio = round2(float64(secondCnt) / float64(pronounTotal))
	}

	numHits := len(reWriterDigits.FindAllString(clean, -1))
	numDensity := 0.0
	if charCount > 0 {
		numDensity = round2(float64(numHits) * 100.0 / float64(charCount))
	}

	avgSent := round1(float64(totalSentChars) / float64(maxInt(1, sentCount)))
	shortRatio := round2(float64(shortCnt) / float64(maxInt(1, sentCount)))
	avgPara := round1(float64(charCount) / float64(maxInt(1, paraCount)))

	// Transitions
	type trCount struct {
		w string
		c int
	}
	var trs []trCount
	for _, w := range writerTransitionCandidates {
		if c := strings.Count(clean, w); c > 0 {
			trs = append(trs, trCount{w: w, c: c})
		}
	}
	sort.Slice(trs, func(i, j int) bool {
		if trs[i].c != trs[j].c {
			return trs[i].c > trs[j].c
		}
		return trs[i].w < trs[j].w
	})
	var topTrans []string
	for i := 0; i < len(trs) && i < 6; i++ {
		topTrans = append(topTrans, trs[i].w)
	}

	// AI slop hits
	var slopHits []string
	for _, p := range writerAISlopPhrases {
		if strings.Contains(clean, p) {
			slopHits = append(slopHits, p)
		}
	}

	voiceLabel := "冷静客观视角"
	if pronounTotal >= 3 {
		switch {
		case firstRatio >= 0.45 && secondRatio >= 0.25:
			voiceLabel = "我与你对话感"
		case firstRatio >= 0.5:
			voiceLabel = "第一人称自述"
		case secondRatio >= 0.45:
			voiceLabel = "第二人称直接对话"
		}
	}

	rhythmLabel := "长短交错稳健"
	switch {
	case avgSent <= 16 && avgPara <= 55:
		rhythmLabel = "短平快高呼吸感"
	case avgSent >= 26 || avgPara >= 110:
		rhythmLabel = "绵密深度长段"
	}

	return WriterStyleMetrics{
		CharCount:          charCount,
		SentenceCount:      sentCount,
		ParagraphCount:     paraCount,
		AvgSentenceLen:     avgSent,
		ShortSentenceRatio: shortRatio,
		AvgParagraphLen:    avgPara,
		QuestionRatio:      round2(float64(qCnt) / float64(maxInt(1, sentCount))),
		ExclamationRatio:   round2(float64(exCnt) / float64(maxInt(1, sentCount))),
		FirstPersonRatio:   firstRatio,
		SecondPersonRatio:  secondRatio,
		NumberDensity:      numDensity,
		VoiceLabel:         voiceLabel,
		RhythmLabel:        rhythmLabel,
		TopTransitions:     topTrans,
		AISlopHits:         slopHits,
	}
}

// AggregateWriterStylometry computes the average quantitative fingerprint across positive samples (#879).
func AggregateWriterStylometry(list []WriterStyleMetrics) WriterStyleMetrics {
	var valid []WriterStyleMetrics
	for _, m := range list {
		if m.CharCount > 0 {
			valid = append(valid, m)
		}
	}
	if len(valid) == 0 {
		return WriterStyleMetrics{}
	}
	n := float64(len(valid))
	var out WriterStyleMetrics
	transFreq := map[string]int{}
	for _, m := range valid {
		out.CharCount += m.CharCount
		out.SentenceCount += m.SentenceCount
		out.ParagraphCount += m.ParagraphCount
		out.AvgSentenceLen += m.AvgSentenceLen
		out.ShortSentenceRatio += m.ShortSentenceRatio
		out.AvgParagraphLen += m.AvgParagraphLen
		out.QuestionRatio += m.QuestionRatio
		out.ExclamationRatio += m.ExclamationRatio
		out.FirstPersonRatio += m.FirstPersonRatio
		out.SecondPersonRatio += m.SecondPersonRatio
		out.NumberDensity += m.NumberDensity
		for _, t := range m.TopTransitions {
			transFreq[t]++
		}
	}
	out.AvgSentenceLen = round1(out.AvgSentenceLen / n)
	out.ShortSentenceRatio = round2(out.ShortSentenceRatio / n)
	out.AvgParagraphLen = round1(out.AvgParagraphLen / n)
	out.QuestionRatio = round2(out.QuestionRatio / n)
	out.ExclamationRatio = round2(out.ExclamationRatio / n)
	out.FirstPersonRatio = round2(out.FirstPersonRatio / n)
	out.SecondPersonRatio = round2(out.SecondPersonRatio / n)
	out.NumberDensity = round2(out.NumberDensity / n)

	type kv struct {
		k string
		v int
	}
	var kvs []kv
	for k, v := range transFreq {
		kvs = append(kvs, kv{k: k, v: v})
	}
	sort.Slice(kvs, func(i, j int) bool {
		if kvs[i].v != kvs[j].v {
			return kvs[i].v > kvs[j].v
		}
		return kvs[i].k < kvs[j].k
	})
	for i := 0; i < len(kvs) && i < 6; i++ {
		out.TopTransitions = append(out.TopTransitions, kvs[i].k)
	}

	out.VoiceLabel = "冷静客观视角"
	switch {
	case out.FirstPersonRatio >= 0.4 && out.SecondPersonRatio >= 0.25:
		out.VoiceLabel = "我与你对话感"
	case out.FirstPersonRatio >= 0.48:
		out.VoiceLabel = "第一人称自述"
	case out.SecondPersonRatio >= 0.42:
		out.VoiceLabel = "第二人称直接对话"
	}
	out.RhythmLabel = "长短交错稳健"
	switch {
	case out.AvgSentenceLen <= 16 && out.AvgParagraphLen <= 55:
		out.RhythmLabel = "短平快高呼吸感"
	case out.AvgSentenceLen >= 26 || out.AvgParagraphLen >= 110:
		out.RhythmLabel = "绵密深度长段"
	}
	return out
}

// DetectWriterStyleDrift warns when a newly added positive sample clashes sharply
// with the persona's established sentence/paragraph rhythm (#879).
func DetectWriterStyleDrift(base, sample WriterStyleMetrics) string {
	if base.CharCount == 0 || sample.CharCount < 80 {
		return ""
	}
	diffSent := math.Abs(base.AvgSentenceLen - sample.AvgSentenceLen)
	diffPara := math.Abs(base.AvgParagraphLen - sample.AvgParagraphLen)
	if diffSent >= 15 || diffPara >= 85 {
		return fmt.Sprintf("这篇样本节奏（均句 %.0f 字 / 均段 %.0f 字）与当前写手已有样本（均句 %.0f 字 / 均段 %.0f 字）差异较大，建议确认是否混入了不同风格",
			sample.AvgSentenceLen, sample.AvgParagraphLen, base.AvgSentenceLen, base.AvgParagraphLen)
	}
	return ""
}

// AuditWriterAuditionLocal runs deterministic quantitative checks on an audition
// draft to produce a falsifiable 4D writing traffic-light audit (#879).
func AuditWriterAuditionLocal(text string, w *WriterPersonaDoc) (WriterFourLights, WriterStyleMetrics) {
	m := ComputeWriterStylometry(text)
	// 1. No AI slop check (combine built-in AI tells + persona banned words)
	var hits []string
	hits = append(hits, m.AISlopHits...)
	if w != nil {
		for _, bw := range w.BannedWords {
			bw = strings.TrimSpace(bw)
			if bw != "" && strings.Contains(text, bw) {
				hits = append(hits, bw)
			}
		}
	}
	hits = dedupeNonEmptyStrings(hits)
	noSlop := WriterLightItem{Status: "green", Reason: "未命中常见 AI 套话或禁用词"}
	if len(hits) == 1 {
		noSlop = WriterLightItem{
			Status: "yellow",
			Reason: fmt.Sprintf("命中 1 处疑似 AI 套话：%s", hits[0]),
			FixTip: fmt.Sprintf("删去「%s」，直接陈述事实或改用口语转折", hits[0]),
		}
	} else if len(hits) >= 2 {
		noSlop = WriterLightItem{
			Status: "red",
			Reason: fmt.Sprintf("命中 %d 处 AI 套话/禁词：%s", len(hits), strings.Join(hits[:minInt(4, len(hits))], "、")),
			FixTip: "在一句话调教里明确要求「禁用上述过渡套话，用短句直接推进」",
		}
	}

	// 2. Rhythm fit check against target metrics
	rhythm := WriterLightItem{
		Status: "green",
		Reason: fmt.Sprintf("均句 %.1f 字 · 短句 %.0f%% · 均段 %.0f 字（%s）", m.AvgSentenceLen, m.ShortSentenceRatio*100, m.AvgParagraphLen, m.RhythmLabel),
	}
	if w != nil && w.Metrics.AvgSentenceLen > 0 {
		diffS := math.Abs(m.AvgSentenceLen - w.Metrics.AvgSentenceLen)
		diffP := math.Abs(m.AvgParagraphLen - w.Metrics.AvgParagraphLen)
		if diffS > 12 || diffP > 75 {
			rhythm = WriterLightItem{
				Status: "red",
				Reason: fmt.Sprintf("节奏偏离目标：当前均句 %.1f 字/均段 %.0f 字，目标约 %.1f 字/%.0f 字", m.AvgSentenceLen, m.AvgParagraphLen, w.Metrics.AvgSentenceLen, w.Metrics.AvgParagraphLen),
				FixTip: "调教句长与换行频率，对齐目标呼吸感",
			}
		} else if diffS > 6 || diffP > 40 {
			rhythm = WriterLightItem{
				Status: "yellow",
				Reason: fmt.Sprintf("节奏略有偏差：当前均句 %.1f 字（目标 %.1f 字）", m.AvgSentenceLen, w.Metrics.AvgSentenceLen),
				FixTip: "可适当拆短长句或调整分段密度",
			}
		}
	}

	// 3. Opening 120-char hook check
	clean := cleanTextForStylometry(text)
	runes := []rune(clean)
	head := clean
	if len(runes) > 120 {
		head = string(runes[:120])
	}
	badOpeners := []string{"随着科技", "随着时代", "随着互联网", "在当今", "在这个快节奏", "众所周知", "近年来", "今天我们来聊聊"}
	openerHit := ""
	for _, bo := range badOpeners {
		if strings.Contains(head, bo) {
			openerHit = bo
			break
		}
	}
	hook := WriterLightItem{Status: "green", Reason: "前 120 字直切场景或观点，无空泛宏观铺垫"}
	if openerHit != "" {
		hook = WriterLightItem{
			Status: "red",
			Reason: fmt.Sprintf("开头命中空泛铺垫词「%s」", openerHit),
			FixTip: "删掉宏观背景句，用具体场景、数字或反常识判断作为第一句",
		}
	} else if len(runes) < 60 {
		hook = WriterLightItem{Status: "yellow", Reason: "试写篇幅偏短，难以充分判断开篇张力"}
	}

	// 4. Voice match baseline (refined by LLM if available)
	voice := WriterLightItem{
		Status: "green",
		Reason: fmt.Sprintf("当前呈「%s」人称语态，与设定方向一致", m.VoiceLabel),
	}
	if w != nil && w.Metrics.VoiceLabel != "" && m.VoiceLabel != "" && w.Metrics.VoiceLabel != m.VoiceLabel {
		voice = WriterLightItem{
			Status: "yellow",
			Reason: fmt.Sprintf("人称语态略有偏移：当前为「%s」，样本偏向「%s」", m.VoiceLabel, w.Metrics.VoiceLabel),
			FixTip: fmt.Sprintf("一句话调教里明确指定保持「%s」视角", w.Metrics.VoiceLabel),
		}
	}

	return WriterFourLights{
		VoiceMatch:  voice,
		NoAISlop:    noSlop,
		RhythmFit:   rhythm,
		OpeningHook: hook,
	}, m
}

func dedupeNonEmptyStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, s)
	}
	return out
}
