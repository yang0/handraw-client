package server

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var (
	reMultiCountCN = regexp.MustCompile(`([2-9]|[1-9]\d+|[两二三四五六七八九十几多])\s*(?:张|幅|页|组|款|套|版|篇|个场景|个画面|个主题|个版本|个方案|种画风|种风格|种比例)`)
	reMultiCountEN = regexp.MustCompile(`(?i)\b([2-9]|[1-9]\d+|two|three|four|five|six|seven|eight|nine|ten|several|multiple)\s+(?:images?|pics?|pictures?|posters?|cards?|slides?|pages?|variants?|styles?)\b`)
	reSingleCN     = regexp.MustCompile(`(?:^|[^0-9一二三四五六七八九十两])(1|一|单)\s*(?:张|幅|张图|幅图|张海报|张插画|张封面|张配图|张壁纸|张主图|张卡片|图)`)
	reSingleEN     = regexp.MustCompile(`(?i)\b(?:1|one|a\s+single|single)\s+(?:image|pic|picture|poster|card|illustration|artwork)\b`)
	reSlidePrefix  = regexp.MustCompile(`^(?:封面|封底|尾页|结尾|总结|痛点|干货|亮点|步骤|场景|分镜|画面|图|页|第\s*\d+\s*[张页幅幕步]|p\s*\d+|slide\s*\d+|scene\s*\d+|\d+\s*[.、:：)\]])`)
	reExactCountCN = regexp.MustCompile(`([1-9]\d?|[两二三四五六七八九十])\s*(?:张|幅|页|图|张图|幅图|页图文|张配图|张海报|张卡片)`)
	reExactCountEN = regexp.MustCompile(`(?i)\b([1-9]\d?|two|three|four|five|six|seven|eight|nine|ten)\s+(?:images?|pics?|pictures?|posters?|cards?|slides?|pages?)\b`)
	// Strips accidental LLM meta-role/cover/visual-slot prefixes while keeping narrative text intact (#599).
	reCanvasNarrativeMetaLead = regexp.MustCompile(`^(?:主题|开头吸引画面|吸引画面|开场画面|首图画面|封面主视觉|小红书封面图|小红书封面|封面图|封面|尾页总结卡|结尾总结卡|收尾总结卡|总结卡)\s*[：:]\s*`)
)

// stripCanvasNarrativeMetaPrefix removes redundant meta-role labels such as
// "主题：" / "开头吸引画面：" / "小红书封面图：" / "封面：" so each Canvas/XHS
// slide prompt stays focused on pure narrative content (#599).
func stripCanvasNarrativeMetaPrefix(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for i := 0; i < 3; i++ {
		next := strings.TrimSpace(reCanvasNarrativeMetaLead.ReplaceAllString(s, ""))
		if next == "" || next == s {
			break
		}
		s = next
	}
	return s
}

func cleanNarrativePromptSlice(vals []string) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		cleaned := stripCanvasNarrativeMetaPrefix(v)
		if cleaned != "" {
			out[i] = cleaned
		} else {
			out[i] = strings.TrimSpace(v)
		}
	}
	return out
}

func parseCanvasCountToken(tok string) int {
	t := strings.ToLower(strings.TrimSpace(tok))
	if n, err := strconv.Atoi(t); err == nil && n > 0 {
		return n
	}
	switch t {
	case "一", "单", "one":
		return 1
	case "两", "二", "two":
		return 2
	case "三", "three":
		return 3
	case "四", "four":
		return 4
	case "五", "five":
		return 5
	case "六", "six":
		return 6
	case "七", "seven":
		return 7
	case "八", "eight":
		return 8
	case "九", "nine":
		return 9
	case "十", "ten":
		return 10
	default:
		return 0
	}
}

// requestedCanvasImageCount extracts an explicit image count from prompts like
// "做小红书风格6张图" or "6 slides". Returns 0 if no explicit count is stated.
func requestedCanvasImageCount(userPrompt string) int {
	s := strings.TrimSpace(userPrompt)
	if s == "" {
		return 0
	}
	if m := reExactCountCN.FindStringSubmatch(s); len(m) > 1 {
		if n := parseCanvasCountToken(m[1]); n > 0 {
			return n
		}
	}
	if m := reExactCountEN.FindStringSubmatch(s); len(m) > 1 {
		if n := parseCanvasCountToken(m[1]); n > 0 {
			return n
		}
	}
	return 0
}

func hasMultiCanvasImageIntent(userPrompt string) bool {
	s := strings.TrimSpace(userPrompt)
	if s == "" {
		return false
	}
	if reMultiCountCN.MatchString(s) || reMultiCountEN.MatchString(s) {
		return true
	}
	low := strings.ToLower(s)
	multiKeywords := []string{
		"系列", "套图", "组图", "多图", "多张", "多页", "轮播", "连环画", "分镜",
		"九宫格", "四宫格", "六宫格", "多宫格", "小红书笔记", "小红书图文", "图文笔记",
		"对比", "横评", "a/b", "ab测试", "矩阵", "批量", "全套", "分别生成",
		"各画一张", "每张", "拆成", "拆解成", "拆分为", "春夏秋冬", "四季",
		"carousel", "series", "batch", "compare", "comparison",
	}
	for _, kw := range multiKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// hasMatrixComparisonIntent reports whether the user intentionally asked for a
// Cartesian cross-product / comparison matrix (e.g. "对比2种画风×3个主题").
// Plain ordered series requests like "做小红书风格6张图" return false (#251).
func hasMatrixComparisonIntent(userPrompt string) bool {
	low := strings.ToLower(strings.TrimSpace(userPrompt))
	if low == "" {
		return false
	}
	matrixKeywords := []string{
		"对比", "横评", "比较", "组合测试", "排列组合", "矩阵", "笛卡尔", "两两",
		"a/b", "ab测试", "多种画风", "不同画风", "种画风", "多种风格", "不同风格", "种风格",
		"多种比例", "不同比例", "种比例", "分别用", "各用", "×",
		"compare", "comparison", "matrix", "cartesian",
	}
	for _, kw := range matrixKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// hasPerItemRepeatIntent reports whether the user explicitly asked for multiple
// repeated draws per prompt/slide (e.g. "每张生成3份" / "抽卡").
func hasPerItemRepeatIntent(userPrompt string) bool {
	low := strings.ToLower(strings.TrimSpace(userPrompt))
	if low == "" {
		return false
	}
	repeatKeywords := []string{
		"每张生成", "每张出", "每张画", "每组生成", "每组出", "每组画",
		"每页生成", "每页出", "重复生成", "抽卡", "各出", "各生成", "各画",
		"repeat", "per slide", "each prompt",
	}
	for _, kw := range repeatKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// wantsSingleCanvasImage reports whether the user explicitly asked for a single
// image without expressing any multi-image, series, or comparison intent (#232).
func wantsSingleCanvasImage(userPrompt string) bool {
	s := strings.TrimSpace(userPrompt)
	if s == "" || hasMultiCanvasImageIntent(s) {
		return false
	}
	if reSingleCN.MatchString(s) || reSingleEN.MatchString(s) {
		return true
	}
	singlePhrases := []string{"单图", "只要一张", "只出一张", "只做一张", "只要1张", "只出1张", "只做1张"}
	for _, kw := range singlePhrases {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// isPromptModifierClause reports whether a generated prompt item reads like a
// pure style/composition/whitespace/lighting modifier rather than an independent
// scene or subject (#232).
func isPromptModifierClause(item string) bool {
	s := strings.TrimSpace(item)
	if s == "" {
		return false
	}
	if reSlidePrefix.MatchString(strings.ToLower(s)) {
		return false
	}
	modifierStarts := []string{
		"手绘", "插画风", "水彩", "油画", "彩铅", "素描", "涂鸦", "版画", "国风", "日系", "极简风", "扁平风", "赛博", "复古风",
		"画面留白", "留白", "构图", "配色", "色调", "色彩", "光影", "光线", "质感", "线条", "笔触", "氛围", "细节", "背景简洁", "整体风格", "艺术风格", "视觉风格",
	}
	for _, pref := range modifierStarts {
		if strings.HasPrefix(s, pref) {
			return true
		}
	}
	modifierTokens := []string{
		"风格", "质感", "线条", "笔触", "留白", "构图", "主次分明", "无多余装饰", "色调", "配色", "光影", "色彩柔和", "画风",
	}
	hits := 0
	for _, tok := range modifierTokens {
		if strings.Contains(s, tok) {
			hits++
		}
	}
	return hits >= 2
}

// looksLikeSplitSinglePrompt detects when an LLM split one image description
// into multiple aspect clauses (e.g. subject + style + composition/whitespace)
// instead of genuine distinct slides/scenes (#232).
func looksLikeSplitSinglePrompt(items []string) bool {
	if len(items) < 2 || len(items) > 6 {
		return false
	}
	slideMarked := 0
	modifierCount := 0
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if reSlidePrefix.MatchString(strings.ToLower(s)) {
			slideMarked++
		}
		if isPromptModifierClause(s) {
			modifierCount++
		}
	}
	if slideMarked >= 2 {
		return false
	}
	return modifierCount >= 1
}

func joinPromptClauses(items []string) string {
	var parts []string
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		parts = append(parts, s)
	}
	if len(parts) <= 1 {
		if len(parts) == 1 {
			return parts[0]
		}
		return ""
	}
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			prev := parts[i-1]
			if !strings.HasSuffix(prev, "。") && !strings.HasSuffix(prev, "，") &&
				!strings.HasSuffix(prev, "；") && !strings.HasSuffix(prev, "！") &&
				!strings.HasSuffix(prev, ".") && !strings.HasSuffix(prev, ",") &&
				!strings.HasSuffix(prev, ";") {
				b.WriteString("，")
			}
		}
		b.WriteString(p)
	}
	return b.String()
}

func toNonEmptyStringSlice(v any) ([]string, bool) {
	switch arr := v.(type) {
	case []string:
		var out []string
		for _, s := range arr {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
		return out, true
	case []any:
		var out []string
		for _, el := range arr {
			if s, ok := el.(string); ok {
				if t := strings.TrimSpace(s); t != "" {
					out = append(out, t)
				}
			}
		}
		return out, true
	default:
		return nil, false
	}
}

func collapseConstantSlice(vals []string) []string {
	if len(vals) <= 1 {
		return vals
	}
	first := vals[0]
	for _, v := range vals[1:] {
		if v != first {
			return vals
		}
	}
	return []string{first}
}

func dedupeStringSlice(vals []string) []string {
	if len(vals) <= 1 {
		return vals
	}
	seen := make(map[string]bool, len(vals))
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func dedupeCanvasEdges(edges []any) []any {
	if len(edges) <= 1 {
		return edges
	}
	seen := make(map[string]bool, len(edges))
	out := make([]any, 0, len(edges))
	for _, raw := range edges {
		em, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		from, _ := em["from"].(string)
		to, _ := em["to"].(string)
		if from == "" || to == "" || from == to {
			continue
		}
		key := from + "->" + to
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, em)
	}
	return out
}

func asIntCount(v any, def int) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return def
}

func estimateNodeOutputCount(nodeID string, nodeMap map[string]map[string]any, edges []any, visited map[string]bool) int {
	if visited[nodeID] {
		return 1
	}
	visited[nodeID] = true
	defer delete(visited, nodeID)

	node, ok := nodeMap[nodeID]
	if !ok {
		return 1
	}
	ntype, _ := node["type"].(string)
	switch ntype {
	case "parameter":
		if vals, ok := toNonEmptyStringSlice(node["values"]); ok && len(vals) > 0 {
			return len(vals)
		}
		return 1
	case "parameters":
		fields, ok := node["fields"].(map[string]any)
		if !ok {
			return 1
		}
		mode, _ := node["mode"].(string)
		if mode == "" {
			mode = "cartesian"
		}
		if mode == "zip" {
			longest := 1
			for _, v := range fields {
				if vals, ok := toNonEmptyStringSlice(v); ok && len(vals) > longest {
					longest = len(vals)
				}
			}
			return longest
		}
		prod := 1
		for _, v := range fields {
			if vals, ok := toNonEmptyStringSlice(v); ok && len(vals) > 1 {
				prod *= len(vals)
				if prod > 200 {
					return 200
				}
			}
		}
		return prod
	case "combine", "output":
		mode, _ := node["mode"].(string)
		if mode == "" {
			mode = "cartesian"
		}
		var counts []int
		for _, raw := range edges {
			em, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if to, _ := em["to"].(string); to != nodeID {
				continue
			}
			from, _ := em["from"].(string)
			if from == "" {
				continue
			}
			counts = append(counts, estimateNodeOutputCount(from, nodeMap, edges, visited))
		}
		if len(counts) == 0 {
			return 0
		}
		if mode == "zip" {
			longest := 1
			for _, c := range counts {
				if c > longest {
					longest = c
				}
			}
			return longest
		}
		prod := 1
		for _, c := range counts {
			if c > 1 {
				prod *= c
				if prod > 200 {
					return 200
				}
			}
		}
		return prod
	case "themes":
		if data, ok := node["data"].(map[string]any); ok {
			if vals, ok := toNonEmptyStringSlice(data["items"]); ok && len(vals) > 0 {
				return len(vals)
			}
		}
		return 1
	default:
		return 1
	}
}

func normalizeParametersNodeForMultiSeries(node map[string]any, isMatrix bool) {
	fields, ok := node["fields"].(map[string]any)
	if !ok {
		return
	}
	// 1. Always collapse constant arrays (e.g. ["FA-001", "FA-001", ...] -> ["FA-001"]).
	// A repeated constant value never needs to stay length N because length 1 reuses in
	// both cartesian and zip modes (#251).
	stringFields := make(map[string][]string)
	for k, v := range fields {
		vals, ok := toNonEmptyStringSlice(v)
		if !ok || len(vals) == 0 {
			continue
		}
		collapsed := collapseConstantSlice(vals)
		if len(collapsed) != len(vals) {
			fields[k] = collapsed
		}
		stringFields[k] = collapsed
	}

	if isMatrix {
		// In legitimate cartesian matrix comparisons, still deduplicate exact
		// repeated values in each dimension to avoid accidental duplicate outputs.
		mode, _ := node["mode"].(string)
		if mode != "zip" {
			for k, vals := range stringFields {
				deduped := dedupeStringSlice(vals)
				if len(deduped) != len(vals) {
					fields[k] = deduped
				}
			}
		}
		return
	}

	// 2. Non-matrix series (e.g. "做小红书风格6张图"): prevent N×N cartesian explosions.
	// First check multi-value fields.
	multiKeys := make([]string, 0)
	for k, vals := range stringFields {
		if len(vals) > 1 {
			multiKeys = append(multiKeys, k)
		}
	}
	if len(multiKeys) == 0 {
		return
	}
	if len(multiKeys) == 1 {
		k := multiKeys[0]
		deduped := dedupeStringSlice(stringFields[k])
		if len(deduped) != len(stringFields[k]) {
			fields[k] = deduped
		}
		return
	}

	// Multiple fields have len > 1 without matrix/comparison intent!
	// Case A: All multi-value fields share the same length N (e.g. 6 prompts + 6 texts,
	// or 6 prompts + 6 layouts) -> switch mode from cartesian to zip (6 instead of 36!).
	firstLen := len(stringFields[multiKeys[0]])
	allSameLen := true
	for _, k := range multiKeys[1:] {
		if len(stringFields[k]) != firstLen {
			allSameLen = false
			break
		}
	}
	if allSameLen {
		node["mode"] = "zip"
		return
	}

	// Case B: Mismatched multi-value lengths when prompt is the primary slide list.
	if prompts, ok := stringFields["prompt"]; ok && len(prompts) > 1 {
		prompts = dedupeStringSlice(prompts)
		fields["prompt"] = prompts
		stringFields["prompt"] = prompts
		n := len(prompts)

		// Collapse secondary styling dimensions to unified series style.
		for _, dim := range []string{"style1", "ratio", "mode", "colors", "tones", "moods"} {
			if vals, ok := stringFields[dim]; ok && len(vals) > 1 && len(vals) != n {
				fields[dim] = []string{vals[0]}
				stringFields[dim] = []string{vals[0]}
			}
		}
		// Align per-slide fields (text / layout) to N so zip mode succeeds cleanly.
		if texts, ok := stringFields["text"]; ok && len(texts) > 1 && len(texts) != n {
			aligned := make([]string, n)
			for i := 0; i < n; i++ {
				if i < len(texts) {
					aligned[i] = texts[i]
				}
			}
			fields["text"] = aligned
			stringFields["text"] = aligned
		}
		if layouts, ok := stringFields["layout"]; ok && len(layouts) > 1 && len(layouts) != n {
			aligned := make([]string, n)
			for i := 0; i < n; i++ {
				aligned[i] = layouts[i%len(layouts)]
			}
			fields["layout"] = aligned
			stringFields["layout"] = aligned
		}

		// Re-check if >= 2 fields still have len == n -> set zip!
		stillMulti := 0
		for _, vals := range stringFields {
			if len(vals) > 1 {
				stillMulti++
			}
		}
		if stillMulti >= 2 {
			node["mode"] = "zip"
		}
	}
}

func normalizeCanvasNodesAndEdgesForIntent(userPrompt string, nodes []any, edges []any) []any {
	edges = dedupeCanvasEdges(edges)
	explicitSingle := wantsSingleCanvasImage(userPrompt)
	multiIntent := hasMultiCanvasImageIntent(userPrompt)
	isMatrix := hasMatrixComparisonIntent(userPrompt)
	wantsRepeat := hasPerItemRepeatIntent(userPrompt)
	reqCount := requestedCanvasImageCount(userPrompt)

	if !multiIntent {
		for _, rawNode := range nodes {
			node, ok := rawNode.(map[string]any)
			if !ok {
				continue
			}
			ntype, _ := node["type"].(string)
			switch ntype {
			case "parameters":
				fields, ok := node["fields"].(map[string]any)
				if !ok {
					continue
				}
				for k, v := range fields {
					if vals, ok := toNonEmptyStringSlice(v); ok && len(vals) > 1 {
						collapsed := collapseConstantSlice(vals)
						if len(collapsed) != len(vals) {
							fields[k] = collapsed
						}
					}
				}
				if prompts, ok := toNonEmptyStringSlice(fields["prompt"]); ok && len(prompts) > 1 {
					if explicitSingle || looksLikeSplitSinglePrompt(prompts) {
						fields["prompt"] = []string{joinPromptClauses(prompts)}
					}
				}
				if explicitSingle {
					for _, dim := range []string{"style1", "layout", "ratio", "mode", "colors", "tones", "moods", "text"} {
						if vals, ok := toNonEmptyStringSlice(fields[dim]); ok && len(vals) > 1 {
							fields[dim] = []string{vals[0]}
						}
					}
				}
			case "parameter":
				paramKey, _ := node["parameter"].(string)
				if vals, ok := toNonEmptyStringSlice(node["values"]); ok && len(vals) > 1 {
					collapsed := collapseConstantSlice(vals)
					if len(collapsed) != len(vals) {
						node["values"] = collapsed
					}
				}
				if paramKey == "prompt" {
					if prompts, ok := toNonEmptyStringSlice(node["values"]); ok && len(prompts) > 1 {
						if explicitSingle || looksLikeSplitSinglePrompt(prompts) {
							node["values"] = []string{joinPromptClauses(prompts)}
						}
					}
				} else if explicitSingle {
					if vals, ok := toNonEmptyStringSlice(node["values"]); ok && len(vals) > 1 {
						node["values"] = []string{vals[0]}
					}
				}
			case "themes":
				data, ok := node["data"].(map[string]any)
				if !ok {
					continue
				}
				if prompts, ok := toNonEmptyStringSlice(data["items"]); ok && len(prompts) > 1 {
					if explicitSingle || looksLikeSplitSinglePrompt(prompts) {
						data["items"] = []string{joinPromptClauses(prompts)}
					}
				}
			case "styles":
				if !explicitSingle {
					continue
				}
				if data, ok := node["data"].(map[string]any); ok {
					if vals, ok := toNonEmptyStringSlice(data["items"]); ok && len(vals) > 1 {
						data["items"] = []string{vals[0]}
					}
				}
			case "output":
				if explicitSingle {
					node["repeat"] = 1
				}
			}
		}
		return edges
	}

	// Multi-image intent normalization (#251): prevent accidental N×N cartesian or repeat explosions.
	nodeMap := make(map[string]map[string]any, len(nodes))
	for _, rawNode := range nodes {
		node, ok := rawNode.(map[string]any)
		if !ok {
			continue
		}
		if id, _ := node["id"].(string); id != "" {
			nodeMap[id] = node
		}
		ntype, _ := node["type"].(string)
		switch ntype {
		case "parameters":
			normalizeParametersNodeForMultiSeries(node, isMatrix)
			if fields, ok := node["fields"].(map[string]any); ok {
				if prompts, ok := toNonEmptyStringSlice(fields["prompt"]); ok && len(prompts) > 0 {
					fields["prompt"] = cleanNarrativePromptSlice(prompts)
				}
			}
		case "parameter":
			if vals, ok := toNonEmptyStringSlice(node["values"]); ok && len(vals) > 1 {
				collapsed := collapseConstantSlice(vals)
				if len(collapsed) != len(vals) {
					node["values"] = collapsed
				}
			}
			if paramKey, _ := node["parameter"].(string); paramKey == "prompt" {
				if prompts, ok := toNonEmptyStringSlice(node["values"]); ok && len(prompts) > 0 {
					node["values"] = cleanNarrativePromptSlice(prompts)
				}
			}
		case "themes":
			if data, ok := node["data"].(map[string]any); ok {
				if prompts, ok := toNonEmptyStringSlice(data["items"]); ok && len(prompts) > 0 {
					data["items"] = cleanNarrativePromptSlice(prompts)
				}
			}
		}
	}

	// Second pass: normalize combine & output nodes connected to multiple upstream sources,
	// and guard output.repeat against accidental N × N duplication.
	for _, rawNode := range nodes {
		node, ok := rawNode.(map[string]any)
		if !ok {
			continue
		}
		id, _ := node["id"].(string)
		ntype, _ := node["type"].(string)
		if ntype != "combine" && ntype != "output" {
			continue
		}

		// Collect incoming source counts.
		var multiCounts []int
		for _, rawEdge := range edges {
			em, ok := rawEdge.(map[string]any)
			if !ok {
				continue
			}
			if to, _ := em["to"].(string); to != id {
				continue
			}
			from, _ := em["from"].(string)
			if from == "" {
				continue
			}
			c := estimateNodeOutputCount(from, nodeMap, edges, map[string]bool{})
			if c > 1 {
				multiCounts = append(multiCounts, c)
			}
		}
		if !isMatrix && len(multiCounts) >= 2 {
			same := true
			for _, c := range multiCounts[1:] {
				if c != multiCounts[0] {
					same = false
					break
				}
			}
			if same {
				node["mode"] = "zip"
			}
		}

		if ntype == "output" {
			rep := asIntCount(node["repeat"], 1)
			if rep > 1 && !wantsRepeat {
				upCount := estimateNodeOutputCount(id, nodeMap, edges, map[string]bool{})
				if upCount > 1 || (reqCount > 0 && upCount*rep > reqCount && upCount >= reqCount) {
					node["repeat"] = 1
				}
			}
		}
	}

	return edges
}

// normalizeCanvasAssistantResponse ensures single-image user requests (#232)
// and multi-image series requests (#251) produce the intended image count
// without accidental clause splitting, cartesian N×N explosions, or repeat duplication.
func normalizeCanvasAssistantResponse(userPrompt string, resp map[string]any) map[string]any {
	if resp == nil {
		return resp
	}
	if nodes, ok := resp["nodes"].([]any); ok {
		edges, _ := resp["edges"].([]any)
		cleanEdges := normalizeCanvasNodesAndEdgesForIntent(userPrompt, nodes, edges)
		if edges != nil {
			resp["edges"] = cleanEdges
		}
	}
	if rawVal, exists := resp["raw"]; exists {
		switch rv := rawVal.(type) {
		case map[string]any:
			if nodes, ok := rv["nodes"].([]any); ok {
				edges, _ := rv["edges"].([]any)
				cleanEdges := normalizeCanvasNodesAndEdgesForIntent(userPrompt, nodes, edges)
				if edges != nil {
					rv["edges"] = cleanEdges
				}
			}
		case json.RawMessage:
			var parsed map[string]any
			if json.Unmarshal(rv, &parsed) == nil {
				if nodes, ok := parsed["nodes"].([]any); ok {
					edges, _ := parsed["edges"].([]any)
					cleanEdges := normalizeCanvasNodesAndEdgesForIntent(userPrompt, nodes, edges)
					if edges != nil {
						parsed["edges"] = cleanEdges
					}
					resp["raw"] = parsed
				}
			}
		}
	}
	return resp
}
