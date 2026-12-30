package server

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

var validCanvasParamFieldsOrder = []string{
	"prompt",
	"text",
	"refs",
	"style1",
	"layout",
	"ratio",
	"colors",
	"tones",
	"moods",
	"whitespace",
	"mode",
}

var validCanvasParamFieldSet = func() map[string]bool {
	m := make(map[string]bool, len(validCanvasParamFieldsOrder))
	for _, k := range validCanvasParamFieldsOrder {
		m[k] = true
	}
	return m
}()

func canonicalArchitectNodeType(rawType string, nm map[string]any) (string, string) {
	t := strings.ToLower(strings.TrimSpace(rawType))
	switch t {
	case "novel_book", "novel_source", "novel_bible", "novel_director", "novel_video",
		"persona", "topics", "batch_runner",
		"reference", "parameters", "parameter", "combine", "output", "copy", "post",
		"device_mockup", "custom_node":
		return t, ""
	case "mockup", "wallpaper_mockup", "screen_mockup", "device_preview", "multi_device_mockup":
		return "device_mockup", ""
	case "custom", "ai_node", "custom_step", "ai_custom_node", "custom_tool":
		return "custom_node", ""
	case "ref", "image_ref", "ref_image", "screenshot", "screenshots", "asset", "assets", "material", "materials", "input_image":
		return "reference", ""
	case "params", "param_group", "config", "prompt_group", "settings":
		return "parameters", ""
	case "param", "single_param":
		return "parameter", ""
	case "prompt", "prompts", "theme", "themes":
		if _, hasFields := nm["fields"].(map[string]any); hasFields {
			return "parameters", ""
		}
		return "parameter", "prompt"
	case "style", "styles":
		if _, hasFields := nm["fields"].(map[string]any); hasFields {
			return "parameters", ""
		}
		return "parameter", "style1"
	case "merge", "mixer", "join":
		return "combine", ""
	case "generate", "image_output", "render", "image_gen", "generator", "draw":
		return "output", ""
	case "text_copy", "caption", "copywriting", "article", "script":
		return "copy", ""
	case "note", "xhs_post", "assemble", "publish", "card":
		return "post", ""
	default:
		return "", ""
	}
}

func extractPromptCandidateText(v any) string {
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case map[string]any:
		copyTxt := ""
		for _, ck := range []string{"copy", "caption", "text", "文案"} {
			if cs := strings.TrimSpace(asString(val[ck])); cs != "" {
				copyTxt = cs
				break
			}
		}
		for _, k := range []string{"prompt", "theme", "desc", "description", "scene", "visual", "content", "主题"} {
			if s := strings.TrimSpace(asString(val[k])); s != "" {
				if title := strings.TrimSpace(asString(val["title"])); title != "" && !strings.Contains(s, title) && copyTxt == "" {
					s = title + "：" + s
				}
				if copyTxt != "" && !strings.Contains(s, copyTxt) {
					if !strings.HasPrefix(s, "主题：") && !strings.HasPrefix(s, "主题:") {
						s = "主题：" + s
					}
					return s + "\n文案：" + copyTxt
				}
				return s
			}
		}
		if title := strings.TrimSpace(asString(val["title"])); title != "" {
			if copyTxt != "" && !strings.Contains(title, copyTxt) {
				return "主题：" + title + "\n文案：" + copyTxt
			}
			return title
		}
		if copyTxt != "" {
			return copyTxt
		}
	}
	return ""
}

func coerceStringCandidates(raw any) []string {
	switch v := raw.(type) {
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := extractPromptCandidateText(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if s := strings.TrimSpace(v); s != "" {
			return []string{s}
		}
	case map[string]any:
		if s := extractPromptCandidateText(v); s != "" {
			return []string{s}
		}
	}
	return nil
}

func coerceStyleCandidates(raw any) []any {
	switch v := raw.(type) {
	case []string:
		out := make([]any, 0, len(v))
		for _, s := range v {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			switch it := item.(type) {
			case string:
				if t := strings.TrimSpace(it); t != "" {
					out = append(out, t)
				}
			case map[string]any:
				s1 := strings.TrimSpace(firstStr(asString(it["style1"]), asString(it["id"]), asString(it["style"]), asString(it["code"])))
				s2 := strings.TrimSpace(asString(it["style2"]))
				if s1 != "" {
					if s2 != "" {
						out = append(out, map[string]any{"style1": s1, "style2": s2})
					} else {
						out = append(out, s1)
					}
				}
			}
		}
		return out
	case string:
		if t := strings.TrimSpace(v); t != "" {
			return []any{t}
		}
	case map[string]any:
		s1 := strings.TrimSpace(firstStr(asString(v["style1"]), asString(v["id"]), asString(v["style"]), asString(v["code"])))
		s2 := strings.TrimSpace(asString(v["style2"]))
		if s1 != "" {
			if s2 != "" {
				return []any{map[string]any{"style1": s1, "style2": s2}}
			}
			return []any{s1}
		}
	}
	return nil
}

func coerceTagGroupCandidates(raw any) []any {
	switch v := raw.(type) {
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			if sub, ok := toNonEmptyStringSlice(item); ok && len(sub) > 0 {
				out = append(out, sub)
			} else if s := strings.TrimSpace(asString(item)); s != "" {
				out = append(out, []string{s})
			}
		}
		return out
	case []string:
		if len(v) > 0 {
			clean := make([]string, 0, len(v))
			for _, s := range v {
				if t := strings.TrimSpace(s); t != "" {
					clean = append(clean, t)
				}
			}
			if len(clean) > 0 {
				return []any{clean}
			}
		}
	case string:
		if t := strings.TrimSpace(v); t != "" {
			return []any{[]string{t}}
		}
	}
	return nil
}

func sanitizeArchitectParametersNode(nm map[string]any, defaultStyle string) {
	// Guard against LLM putting generation mode ("graphic-text" / "pure-image" / "poster") on node.mode
	// instead of node.fields.mode; node.mode is strictly "cartesian" | "zip".
	rescuedGenMode := ""
	rawNodeMode := strings.ToLower(strings.TrimSpace(asString(nm["mode"])))
	switch rawNodeMode {
	case "zip":
		nm["mode"] = "zip"
	case "cartesian", "":
		nm["mode"] = "cartesian"
	case "graphic-text", "pure-image", "poster":
		rescuedGenMode = rawNodeMode
		nm["mode"] = "cartesian"
	default:
		nm["mode"] = "cartesian"
	}

	rawFields, ok := nm["fields"].(map[string]any)
	if !ok || rawFields == nil {
		if dataMap, ok2 := nm["data"].(map[string]any); ok2 && dataMap != nil {
			rawFields = dataMap
		} else {
			rawFields = map[string]any{}
		}
	}

	// Rescue top-level parameter properties if the LLM placed them directly on the node object.
	topAliases := map[string]string{
		"prompt":       "prompt",
		"prompts":      "prompt",
		"scenes":       "prompt",
		"items":        "prompt",
		"text":         "text",
		"texts":        "text",
		"style":        "style1",
		"style1":       "style1",
		"layout":       "layout",
		"layouts":      "layout",
		"ratio":        "ratio",
		"aspectRatio":  "ratio",
		"aspect_ratio": "ratio",
		"colors":       "colors",
		"tones":        "tones",
		"moods":        "moods",
		"whitespace":   "whitespace",
	}
	for srcKey, dstKey := range topAliases {
		if val, exists := nm[srcKey]; exists {
			if _, already := rawFields[dstKey]; !already {
				rawFields[dstKey] = val
			}
			delete(nm, srcKey)
		}
	}
	delete(nm, "data")

	// Normalize field key aliases inside fields.
	fieldAliases := map[string]string{
		"prompts":      "prompt",
		"scenes":       "prompt",
		"themes":       "prompt",
		"description":  "prompt",
		"texts":        "text",
		"caption":      "text",
		"style":        "style1",
		"styles":       "style1",
		"layouts":      "layout",
		"aspectRatio":  "ratio",
		"aspect_ratio": "ratio",
		"color":        "colors",
		"tone":         "tones",
		"mood":         "moods",
	}
	for alias, canonical := range fieldAliases {
		if val, exists := rawFields[alias]; exists {
			if _, already := rawFields[canonical]; !already {
				rawFields[canonical] = val
			}
			delete(rawFields, alias)
		}
	}
	if rescuedGenMode != "" {
		if _, hasMode := rawFields["mode"]; !hasMode {
			rawFields["mode"] = []string{rescuedGenMode}
		}
	}

	cleanFields := make(map[string]any)

	if prompts := coerceStringCandidates(rawFields["prompt"]); len(prompts) > 0 {
		cleanFields["prompt"] = prompts
	} else {
		cleanFields["prompt"] = []string{""}
	}

	if texts := coerceStringCandidates(rawFields["text"]); len(texts) > 0 {
		cleanFields["text"] = texts
	}

	if styles := coerceStyleCandidates(rawFields["style1"]); len(styles) > 0 {
		allStrings := true
		sSlice := make([]string, 0, len(styles))
		for _, it := range styles {
			if s, ok := it.(string); ok {
				sSlice = append(sSlice, s)
			} else {
				allStrings = false
			}
		}
		if allStrings {
			cleanFields["style1"] = sSlice
		} else {
			cleanFields["style1"] = styles
		}
	} else if defaultStyle != "" {
		cleanFields["style1"] = []string{defaultStyle}
	}

	if layouts := coerceStringCandidates(rawFields["layout"]); len(layouts) > 0 {
		cleanFields["layout"] = layouts
	} else if _, hadLayout := rawFields["layout"]; hadLayout {
		cleanFields["layout"] = []string{""}
	}

	if ratios := coerceStringCandidates(rawFields["ratio"]); len(ratios) > 0 {
		cleanFields["ratio"] = ratios
	} else {
		cleanFields["ratio"] = []string{"3:4"}
	}

	if modes := coerceStringCandidates(rawFields["mode"]); len(modes) > 0 {
		validModes := make([]string, 0, len(modes))
		for _, m := range modes {
			ml := strings.ToLower(strings.TrimSpace(m))
			if ml == "graphic-text" || ml == "pure-image" || ml == "poster" {
				validModes = append(validModes, ml)
			}
		}
		if len(validModes) > 0 {
			cleanFields["mode"] = validModes
		}
	}

	if ws := coerceStringCandidates(rawFields["whitespace"]); len(ws) > 0 {
		cleanFields["whitespace"] = ws
	}

	for _, groupKey := range []string{"colors", "tones", "moods"} {
		if groups := coerceTagGroupCandidates(rawFields[groupKey]); len(groups) > 0 {
			cleanFields[groupKey] = groups
		}
	}

	if refsRaw, exists := rawFields["refs"]; exists {
		if refsArr, ok := refsRaw.([]any); ok && len(refsArr) > 0 {
			cleanFields["refs"] = refsArr
		}
	}

	// Build a strictly valid fieldOrder matching keys in cleanFields.
	order := make([]string, 0, len(cleanFields))
	seen := make(map[string]bool, len(cleanFields))
	if rawOrder, ok := toNonEmptyStringSlice(nm["fieldOrder"]); ok {
		for _, fk := range rawOrder {
			if mapped, isAlias := fieldAliases[fk]; isAlias {
				fk = mapped
			}
			if validCanvasParamFieldSet[fk] && !seen[fk] {
				if _, exists := cleanFields[fk]; exists {
					seen[fk] = true
					order = append(order, fk)
				}
			}
		}
	}
	for _, fk := range validCanvasParamFieldsOrder {
		if !seen[fk] {
			if _, exists := cleanFields[fk]; exists {
				seen[fk] = true
				order = append(order, fk)
			}
		}
	}

	nm["fields"] = cleanFields
	nm["fieldOrder"] = order

	// Preserve optional per-theme custom filenames aligned to fields.prompt (#850).
	promptCount := 1
	if prompts, ok := cleanFields["prompt"].([]string); ok && len(prompts) > 0 {
		promptCount = len(prompts)
	}
	if rawFNs := rawFields["fileName"]; rawFNs != nil {
		fns := make([]string, promptCount)
		hasAnyFN := false
		switch fv := rawFNs.(type) {
		case []string:
			for i := 0; i < promptCount && i < len(fv); i++ {
				fns[i] = strings.TrimSpace(fv[i])
				if fns[i] != "" {
					hasAnyFN = true
				}
			}
		case []any:
			for i := 0; i < promptCount && i < len(fv); i++ {
				fns[i] = strings.TrimSpace(asString(fv[i]))
				if fns[i] != "" {
					hasAnyFN = true
				}
			}
		}
		if hasAnyFN {
			cleanFields["fileName"] = fns
			if !seen["fileName"] {
				order = append(order, "fileName")
				nm["fieldOrder"] = order
			}
		}
	}
	if pfx := strings.TrimSpace(asString(nm["fileNamePrefix"])); pfx != "" {
		nm["fileNamePrefix"] = pfx
	} else {
		delete(nm, "fileNamePrefix")
	}

	// Sanitize per-theme exclusive reference hints & slots aligned to fields.prompt length.
	rawHints := nm["themeRefHints"]
	if rawHints == nil {
		for _, alias := range []string{"theme_ref_hints", "pageRefHints", "page_ref_hints"} {
			if v, ok := nm[alias]; ok {
				rawHints = v
				delete(nm, alias)
				break
			}
		}
	}
	hasNonEmptyHint := false
	if rawHints != nil {
		hints := make([]string, promptCount)
		switch hv := rawHints.(type) {
		case []string:
			for i := 0; i < promptCount && i < len(hv); i++ {
				hints[i] = strings.TrimSpace(hv[i])
				if hints[i] != "" {
					hasNonEmptyHint = true
				}
			}
		case []any:
			for i := 0; i < promptCount && i < len(hv); i++ {
				hints[i] = strings.TrimSpace(asString(hv[i]))
				if hints[i] != "" {
					hasNonEmptyHint = true
				}
			}
		}
		if hasNonEmptyHint {
			nm["themeRefHints"] = hints
		} else {
			delete(nm, "themeRefHints")
		}
	}
	if rawThemeRefs, exists := nm["themeRefs"]; exists {
		if arr, ok := rawThemeRefs.([]any); ok {
			cleanSlots := make([][]any, promptCount)
			hasAnyRef := false
			for i := 0; i < promptCount; i++ {
				if i < len(arr) {
					if slot, okSlot := arr[i].([]any); okSlot && len(slot) > 0 {
						cleanSlots[i] = slot
						hasAnyRef = true
						continue
					}
				}
				cleanSlots[i] = []any{}
			}
			if hasAnyRef {
				nm["themeRefs"] = cleanSlots
			} else {
				delete(nm, "themeRefs")
			}
		} else {
			delete(nm, "themeRefs")
		}
	}

	// Smart default mode: multi-page storyboard with 1-to-1 per-page layouts, ratios, or per-page role hints
	// (and at most 1 style) should pair sequentially ("zip") rather than exploding into N*N Cartesian pairs.
	styleLen := candidateSliceLen(cleanFields["style1"])
	layoutLen := candidateSliceLen(cleanFields["layout"])
	ratioLen := candidateSliceLen(cleanFields["ratio"])
	if promptCount > 1 && styleLen <= 1 {
		if (ratioLen <= 1 && (hasNonEmptyHint || layoutLen == promptCount)) || ratioLen == promptCount {
			nm["mode"] = "zip"
		}
	}
}

func candidateSliceLen(v any) int {
	switch s := v.(type) {
	case []string:
		return len(s)
	case []any:
		return len(s)
	default:
		return 0
	}
}

var (
	reThemeRefIndexArabic  = regexp.MustCompile(`(?:(?:主题|分镜|场景)\s*([1-9]\d?)(?:\s*[页张幕组])?|第\s*([1-9]\d?)\s*[页张幕组])`)
	reThemeRefIndexOrdinal = regexp.MustCompile(`([1-9]\d?)\s*号(?:主题|分镜|场景|页)`)
	reThemeRefIndexChinese = regexp.MustCompile(`(?:(?:主题|分镜|场景)\s*([一二三四五六七八九十])(?:\s*[页张幕组])?|第\s*([一二三四五六七八九十])\s*[页张幕组])`)
)

func parsePerThemeRefIndex(title string) int {
	t := strings.TrimSpace(title)
	if t == "" {
		return 0
	}
	if m := reThemeRefIndexArabic.FindStringSubmatch(t); len(m) >= 3 {
		tok := firstStr(m[1], m[2])
		if n, err := strconv.Atoi(tok); err == nil && n > 0 {
			return n
		}
	}
	if m := reThemeRefIndexOrdinal.FindStringSubmatch(t); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			return n
		}
	}
	if m := reThemeRefIndexChinese.FindStringSubmatch(t); len(m) >= 3 {
		tok := firstStr(m[1], m[2])
		cn := map[string]int{"一": 1, "二": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9, "十": 10}
		if n := cn[tok]; n > 0 {
			return n
		}
	}
	return 0
}

// foldPerThemeReferenceNodes folds redundant empty per-theme reference nodes (e.g. "主题1专属角色参考图",
// "主题2专属角色参考图", "主题3专属角色参考图") into parameters.themeRefHints so shared global characters stay
// on one reference node while per-page characters live inside each theme card without cross-page leakage.
func foldPerThemeReferenceNodes(
	nodes []map[string]any,
	nodeByID map[string]map[string]any,
) ([]map[string]any, map[string]map[string]any) {
	var paramNode map[string]any
	promptCount := 0
	for _, n := range nodes {
		if asString(n["type"]) != "parameters" {
			continue
		}
		fields, _ := n["fields"].(map[string]any)
		if fields == nil {
			continue
		}
		if cnt := candidateSliceLen(fields["prompt"]); cnt >= 2 {
			paramNode = n
			promptCount = cnt
			break
		}
	}
	if paramNode == nil || promptCount < 2 {
		return nodes, nodeByID
	}

	hints := make([]string, promptCount)
	switch existing := paramNode["themeRefHints"].(type) {
	case []string:
		for i := 0; i < promptCount && i < len(existing); i++ {
			hints[i] = strings.TrimSpace(existing[i])
		}
	case []any:
		for i := 0; i < promptCount && i < len(existing); i++ {
			hints[i] = strings.TrimSpace(asString(existing[i]))
		}
	}

	foldedIDs := map[string]bool{}
	for _, n := range nodes {
		if asString(n["type"]) != "reference" {
			continue
		}
		// Never drop a reference node that already holds real uploaded/selected images.
		if refs, ok := n["refs"].([]any); ok && len(refs) > 0 {
			continue
		}
		title := strings.TrimSpace(asString(n["title"]))
		idx := parsePerThemeRefIndex(title)
		if idx < 1 || idx > promptCount {
			continue
		}
		slot := idx - 1
		if hints[slot] == "" {
			hints[slot] = title
		} else if !strings.Contains(hints[slot], title) {
			hints[slot] = hints[slot] + " / " + title
		}
		foldedIDs[asString(n["id"])] = true
	}

	if len(foldedIDs) == 0 {
		return nodes, nodeByID
	}

	paramNode["themeRefHints"] = hints
	fields, _ := paramNode["fields"].(map[string]any)
	if fields != nil && candidateSliceLen(fields["style1"]) <= 1 && candidateSliceLen(fields["ratio"]) <= 1 {
		paramNode["mode"] = "zip"
	}

	kept := make([]map[string]any, 0, len(nodes)-len(foldedIDs))
	keptByID := make(map[string]map[string]any, len(nodes)-len(foldedIDs))
	for _, n := range nodes {
		id := asString(n["id"])
		if foldedIDs[id] {
			continue
		}
		kept = append(kept, n)
		keptByID[id] = n
	}
	return kept, keptByID
}

type parsedCastingCharacter struct {
	Name string
	Desc string
}

var (
	reCastingLeadingBullet = regexp.MustCompile(`^\s*(?:\d+\s*[.、)）]|[-•·*])\s*`)
	reCastingLabelSplit    = regexp.MustCompile(`^([^：:]{1,16}?)[：:]\s*(.+)$`)
	reCastingQuotedName    = regexp.MustCompile(`[「『《“"（(]([^」』》”"）)]{1,10})[」』》”"）)]`)
	reCastingSentenceBreak = regexp.MustCompile(`([。！!？?])\s*`)
	castingAttrKeySet      = map[string]bool{
		"外貌": true, "外观": true, "发型": true, "发色": true, "头发": true,
		"五官": true, "脸型": true, "眼睛": true, "眼神": true, "神态": true,
		"表情": true, "气质": true, "风格": true, "画风": true, "穿搭": true,
		"服装": true, "服饰": true, "衣着": true, "衣服": true, "上衣": true,
		"下装": true, "鞋帽": true, "配色": true, "颜色": true, "色彩": true,
		"配饰": true, "饰品": true, "道具": true, "物品": true, "年龄": true,
		"性别": true, "身高": true, "体型": true, "身材": true, "体态": true,
		"职业": true, "身份": true, "性格": true, "特点": true, "特征": true,
		"背景": true, "场景": true, "环境": true, "动作": true, "姿势": true,
		"姿态": true, "视角": true, "镜头": true, "构图": true, "光影": true,
		"色调": true, "氛围": true, "质感": true, "材质": true, "细节": true,
		"备注": true, "要求": true, "注意": true, "说明": true, "补充": true,
		"提示": true, "禁止": true, "避免": true, "正面": true, "侧面": true,
		"背面": true, "左侧": true, "右侧": true, "头像": true, "全身": true,
		"半身": true, "三视图": true, "四视图": true, "主题": true, "文案": true,
		"标题": true, "正文": true, "标签": true, "作用": true, "用途": true,
		"角色长相": true, "核心特征": true, "标志穿搭": true, "标志服饰": true,
		"外貌特征": true, "核心穿搭": true, "整体风格": true, "角色设定": true,
	}
	castingSharedPrefixes = []string{
		"两人均", "两人都", "两人", "二人均", "二人都", "二人",
		"双方均", "双方", "两者", "三人均", "三人都", "三人",
		"他们均", "他们都", "他们", "她们均", "她们都", "她们",
		"全员均", "全员都", "全员", "整体均", "整体上", "整体", "共同",
	}
)

func normalizeCastingCharacterLabel(raw string) string {
	s := strings.TrimSpace(reCastingLeadingBullet.ReplaceAllString(raw, ""))
	if m := reCastingQuotedName.FindStringSubmatch(s); len(m) == 2 {
		if q := strings.TrimSpace(m[1]); q != "" && !castingAttrKeySet[q] {
			return q
		}
	}
	s = strings.Trim(s, "「」『』《》“”\"'()（）[]【】 ")
	if s == "" || castingAttrKeySet[s] {
		return ""
	}
	runes := []rune(s)
	if len(runes) == 0 || len(runes) > 10 {
		return ""
	}
	// Reject labels that look like full clauses rather than a character name/role.
	if strings.ContainsAny(s, "，,。；;！？!?的了是在有和与") && len(runes) > 4 {
		return ""
	}
	return s
}

func extractSharedCastingSuffix(seg string) (string, bool) {
	s := strings.TrimSpace(seg)
	s = strings.TrimRight(s, "。.;；!！?？ ")
	if s == "" {
		return "", false
	}
	for _, p := range castingSharedPrefixes {
		if strings.HasPrefix(s, p) {
			rest := strings.TrimLeft(strings.TrimPrefix(s, p), "：:，,、 ")
			if len([]rune(rest)) >= 3 {
				return rest, true
			}
		}
	}
	return "", false
}

// parseMultiCharacterCastingNote detects when a single character casting note
// packs 2-6 labeled characters together (e.g. "女生：...；男生：...；两人手绘淡彩质感")
// and returns one entry per character while avoiding false positives on single-character
// attribute lists (e.g. "发型：...；穿搭：..."). (#639)
func parseMultiCharacterCastingNote(note string) []parsedCastingCharacter {
	trimmed := strings.TrimSpace(note)
	if trimmed == "" || (!strings.Contains(trimmed, "：") && !strings.Contains(trimmed, ":")) {
		return nil
	}
	normalized := strings.NewReplacer("\r\n", "\n", "\r", "\n", "；", "\n", ";", "\n").Replace(trimmed)
	normalized = reCastingSentenceBreak.ReplaceAllString(normalized, "$1\n")
	rawLines := strings.Split(normalized, "\n")

	var entries []parsedCastingCharacter
	var shared []string
	seenNames := map[string]bool{}

	for _, line := range rawLines {
		seg := strings.TrimSpace(reCastingLeadingBullet.ReplaceAllString(line, ""))
		if seg == "" {
			continue
		}
		if m := reCastingLabelSplit.FindStringSubmatch(seg); len(m) == 3 {
			label := normalizeCastingCharacterLabel(m[1])
			desc := strings.TrimSpace(strings.TrimRight(m[2], "。.;；"))
			if label != "" && len([]rune(desc)) >= 4 {
				if !seenNames[label] {
					seenNames[label] = true
					entries = append(entries, parsedCastingCharacter{Name: label, Desc: desc})
					continue
				}
			}
		}
		if len(entries) >= 2 {
			if suf, ok := extractSharedCastingSuffix(seg); ok {
				shared = append(shared, suf)
				continue
			}
		}
		if len(entries) > 0 {
			clean := strings.TrimSpace(strings.TrimRight(seg, "。.;；"))
			if clean != "" {
				entries[len(entries)-1].Desc += "；" + clean
			}
		}
	}

	if len(entries) < 2 || len(entries) > 6 {
		return nil
	}
	if len(shared) > 0 {
		suffix := strings.Join(shared, "；")
		for i := range entries {
			if !strings.Contains(entries[i].Desc, suffix) {
				entries[i].Desc += "；" + suffix
			}
		}
	}
	return entries
}

// splitMultiCharacterReferenceNodes enforces the "one character per casting node"
// rule (#639): if the LLM packs 2-6 labeled characters into a single empty character
// reference node, split it into independent reference nodes wired in parallel to the
// same downstream consumers, each defaulting to a 16:9 turnaround sheet.
func splitMultiCharacterReferenceNodes(
	nodes []map[string]any,
	nodeByID map[string]map[string]any,
	rawEdges []any,
) ([]map[string]any, map[string]map[string]any, []any) {
	splitMap := map[string][]string{}
	outNodes := make([]map[string]any, 0, len(nodes)+4)
	outByID := make(map[string]map[string]any, len(nodeByID)+4)

	usedIDs := map[string]bool{}
	for _, n := range nodes {
		if id := asString(n["id"]); id != "" {
			usedIDs[id] = true
		}
	}

	for _, n := range nodes {
		id := asString(n["id"])
		if asString(n["type"]) != "reference" || !isCharacterReferenceNode(n) {
			outNodes = append(outNodes, n)
			outByID[id] = n
			continue
		}
		if refs, ok := n["refs"].([]any); ok && len(refs) > 0 {
			outNodes = append(outNodes, n)
			outByID[id] = n
			continue
		}
		note := strings.TrimSpace(asString(n["defaultNote"]))
		chars := parseMultiCharacterCastingNote(note)
		if len(chars) < 2 {
			outNodes = append(outNodes, n)
			outByID[id] = n
			continue
		}

		baseX, okX := asCoordFloat(n["x"])
		if !okX {
			baseX = 36
		}
		baseY, okY := asCoordFloat(n["y"])
		if !okY {
			baseY = 52
		}
		view := strings.TrimSpace(asString(n["portraitView"]))
		if view != "four_view" && view != "three_view" {
			if strings.Contains(note, "四视图") || strings.Contains(asString(n["title"]), "四视图") {
				view = "four_view"
			} else {
				view = "three_view"
			}
		}
		pCount := asIntCount(n["portraitCount"], 1)
		if pCount < 1 {
			pCount = 1
		} else if pCount > 6 {
			pCount = 6
		}
		refMode := asString(n["refMode"])
		if refMode != "variants" {
			refMode = "bundle"
		}

		newIDs := make([]string, 0, len(chars))
		for i, ch := range chars {
			base := id
			if base == "" {
				base = "ref_char"
			}
			cid := fmt.Sprintf("%s_%d", base, i+1)
			for seq := 2; usedIDs[cid]; seq++ {
				cid = fmt.Sprintf("%s_%d_%d", base, i+1, seq)
			}
			usedIDs[cid] = true
			child := map[string]any{
				"id":            cid,
				"type":          "reference",
				"title":         fmt.Sprintf("第1步 · 「%s」角色定妆", ch.Name),
				"sourceMode":    "generate",
				"portraitRatio": "16:9",
				"portraitView":  view,
				"portraitCount": pCount,
				"refMode":       refMode,
				"defaultRole":   "角色长相",
				"defaultNote":   ch.Desc,
				"refs":          []any{},
				"x":             baseX,
				"y":             baseY + float64(i)*380,
			}
			outNodes = append(outNodes, child)
			outByID[cid] = child
			newIDs = append(newIDs, cid)
		}
		splitMap[id] = newIDs
	}

	if len(splitMap) == 0 {
		return nodes, nodeByID, rawEdges
	}

	outEdges := make([]any, 0, len(rawEdges)+len(splitMap)*2)
	edgeIdx := 1
	for _, item := range rawEdges {
		em, ok := item.(map[string]any)
		if !ok || em == nil {
			continue
		}
		from := asString(em["from"])
		to := asString(em["to"])
		fromList := splitMap[from]
		toList := splitMap[to]
		if len(fromList) == 0 && len(toList) == 0 {
			outEdges = append(outEdges, em)
			continue
		}
		if len(fromList) == 0 {
			fromList = []string{from}
		}
		if len(toList) == 0 {
			toList = []string{to}
		}
		baseEID := asString(em["id"])
		if baseEID == "" {
			baseEID = fmt.Sprintf("e_split_%d", edgeIdx)
		}
		for _, nf := range fromList {
			for _, nt := range toList {
				cp := make(map[string]any, len(em)+1)
				for k, v := range em {
					cp[k] = v
				}
				cp["id"] = fmt.Sprintf("%s_%d", baseEID, edgeIdx)
				cp["from"] = nf
				cp["to"] = nt
				outEdges = append(outEdges, cp)
				edgeIdx++
			}
		}
	}

	return outNodes, outByID, outEdges
}

func sanitizeArchitectParameterNode(nm map[string]any, forcedParam, defaultStyle string) {
	param := strings.TrimSpace(asString(nm["parameter"]))
	if forcedParam != "" && param == "" {
		param = forcedParam
	}
	switch strings.ToLower(param) {
	case "style", "styles":
		param = "style1"
	case "prompts", "theme", "themes", "scene", "scenes":
		param = "prompt"
	case "texts", "caption":
		param = "text"
	case "aspectratio", "aspect_ratio":
		param = "ratio"
	}
	if !validCanvasParamFieldSet[param] || param == "refs" {
		param = "prompt"
	}
	nm["parameter"] = param

	rawVals := nm["values"]
	if rawVals == nil {
		if v, ok := nm["value"]; ok {
			rawVals = v
			delete(nm, "value")
		} else if dataMap, ok := nm["data"].(map[string]any); ok {
			rawVals = dataMap["items"]
			delete(nm, "data")
		}
	}

	if param == "style1" {
		styles := coerceStyleCandidates(rawVals)
		if len(styles) == 0 {
			styles = []any{firstStr(defaultStyle, "FA-002")}
		}
		nm["values"] = styles
		return
	}
	if param == "colors" || param == "tones" || param == "moods" {
		groups := coerceTagGroupCandidates(rawVals)
		if len(groups) == 0 {
			groups = []any{[]string{}}
		}
		nm["values"] = groups
		return
	}
	vals := coerceStringCandidates(rawVals)
	if len(vals) == 0 {
		switch param {
		case "ratio":
			vals = []string{"3:4"}
		case "mode":
			vals = []string{"graphic-text"}
		default:
			vals = []string{""}
		}
	}
	nm["values"] = vals
}

func isValidCanvasV2Edge(fromType, toType string) bool {
	switch toType {
	case "topics":
		return fromType == "persona"
	case "batch_runner":
		switch fromType {
		case "persona", "topics", "parameters", "parameter", "reference", "combine", "copy":
			return true
		}
		return false
	case "novel_book":
		return false
	case "novel_source":
		return fromType == "novel_book"
	case "novel_bible":
		return fromType == "novel_source"
	case "novel_director":
		switch fromType {
		case "novel_source", "novel_bible", "reference", "copy", "parameters":
			return true
		}
		return false
	case "novel_video":
		return fromType == "novel_director"
	case "post":
		return fromType == "output" || fromType == "copy" || fromType == "device_mockup" || fromType == "custom_node"
	case "device_mockup":
		return fromType == "output" || fromType == "reference"
	case "custom_node":
		switch fromType {
		case "parameters", "parameter", "reference", "output", "copy", "custom_node":
			return true
		}
		return false
	case "parameters":
		return fromType == "custom_node"
	case "reference":
		return fromType == "output"
	case "combine", "output", "copy":
		switch fromType {
		case "reference", "parameters", "parameter", "combine", "custom_node":
			return true
		}
		return false
	default:
		// parameter, persona have NO incoming port!
		return false
	}
}

func architectNodeDefaultSize(ntype string) (int, int) {
	switch ntype {
	case "parameters":
		return 390, 340
	case "batch_runner", "novel_director", "novel_video":
		return 372, 340
	case "novel_bible":
		return 364, 320
	case "device_mockup":
		return 360, 340
	case "custom_node":
		return 360, 320
	case "topics", "copy", "novel_source", "novel_book":
		return 360, 290
	case "reference":
		return 340, 560
	case "persona":
		return 320, 280
	default:
		return 300, 250
	}
}

func asAnySlice(v any) []any {
	switch arr := v.(type) {
	case []any:
		return arr
	case []map[string]any:
		out := make([]any, 0, len(arr))
		for _, item := range arr {
			out = append(out, item)
		}
		return out
	default:
		return nil
	}
}

func asCoordFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n, true
		}
	}
	return 0, false
}

// sanitizeArchitectProposalGraph cleans up LLM-generated nodes & edges so that:
// 1. Every node has a valid v2 type, unique ID, and array-typed candidate fields;
// 2. Sequential LLM edge mistakes (e.g. reference -> parameters, output -> copy) are
//    rewired to match Canvas v2 port semantics so upstream inputs reach output & copy;
// 3. Missing, overlapping, or backward-looping coordinates are laid out left-to-right.
func sanitizeArchitectProposalGraph(rawNodes []any, rawEdges []any, wfType string, defaultStyle string) ([]any, []any) {
	cleanNodes := make([]map[string]any, 0, len(rawNodes))
	nodeByID := make(map[string]map[string]any, len(rawNodes))

	for idx, item := range rawNodes {
		orig, ok := item.(map[string]any)
		if !ok || orig == nil {
			continue
		}
		nm := make(map[string]any, len(orig)+4)
		for k, v := range orig {
			nm[k] = v
		}
		canonType, forcedParam := canonicalArchitectNodeType(asString(nm["type"]), nm)
		if canonType == "" {
			continue
		}
		nm["type"] = canonType

		id := strings.TrimSpace(asString(nm["id"]))
		if id == "" || nodeByID[id] != nil {
			base := id
			if base == "" {
				base = fmt.Sprintf("%s_%d", canonType, idx+1)
			}
			cand := base
			seq := 2
			for nodeByID[cand] != nil {
				cand = fmt.Sprintf("%s_%d", base, seq)
				seq++
			}
			id = cand
		}
		nm["id"] = id

		switch canonType {
		case "parameters":
			sanitizeArchitectParametersNode(nm, defaultStyle)
		case "parameter":
			sanitizeArchitectParameterNode(nm, forcedParam, defaultStyle)
		case "reference":
			if asString(nm["refMode"]) != "variants" {
				nm["refMode"] = "bundle"
			}
			if strings.EqualFold(strings.TrimSpace(asString(nm["sourceMode"])), "generate") {
				nm["sourceMode"] = "generate"
			} else if strings.TrimSpace(asString(nm["sourceMode"])) != "" {
				nm["sourceMode"] = "upload"
			}
			if pr := strings.TrimSpace(asString(nm["portraitRatio"])); pr != "" && pr != "3:4" && pr != "1:1" && pr != "16:9" {
				nm["portraitRatio"] = "16:9"
			}
			if pv := strings.ToLower(strings.TrimSpace(asString(nm["portraitView"]))); pv != "" {
				switch pv {
				case "three_view", "four_view":
					nm["portraitView"] = pv
					nm["portraitRatio"] = "16:9"
				case "headshot":
					nm["portraitView"] = pv
					if strings.TrimSpace(asString(nm["portraitRatio"])) == "" {
						nm["portraitRatio"] = "1:1"
					}
				case "full_body":
					nm["portraitView"] = pv
					if strings.TrimSpace(asString(nm["portraitRatio"])) == "" {
						nm["portraitRatio"] = "3:4"
					}
				default:
					delete(nm, "portraitView")
				}
			}
			if pc := asIntCount(nm["portraitCount"], 0); pc > 0 {
				if pc > 6 {
					pc = 6
				}
				nm["portraitCount"] = pc
			}
			if strings.TrimSpace(asString(nm["title"])) == "" {
				if asString(nm["sourceMode"]) == "generate" {
					nm["title"] = "第1步 · 角色定妆"
				} else {
					nm["title"] = "参考图"
				}
			}
			if _, ok := nm["refs"].([]any); !ok {
				nm["refs"] = []any{}
			}
		case "combine":
			if strings.ToLower(strings.TrimSpace(asString(nm["mode"]))) == "zip" {
				nm["mode"] = "zip"
			} else {
				nm["mode"] = "cartesian"
			}
		case "output":
			if strings.ToLower(strings.TrimSpace(asString(nm["mode"]))) == "zip" {
				nm["mode"] = "zip"
			} else {
				nm["mode"] = "cartesian"
			}
			rep := asIntCount(nm["repeat"], 1)
			if rep < 1 {
				rep = 1
			}
			if rep > 200 {
				rep = 200
			}
			nm["repeat"] = rep
			res := strings.ToLower(strings.TrimSpace(asString(nm["resolution"])))
			if res != "1k" && res != "2k" && res != "4k" {
				res = "1k"
			}
			nm["resolution"] = res
		case "copy":
			plat := strings.ToLower(strings.TrimSpace(asString(nm["platform"])))
			switch plat {
			case "xiaohongshu", "wechat", "douyin", "moments":
			default:
				plat = "xiaohongshu"
			}
			nm["platform"] = plat
		case "post":
			plat := strings.ToLower(strings.TrimSpace(asString(nm["platform"])))
			switch plat {
			case "xiaohongshu", "wechat", "douyin", "moments":
			default:
				plat = "xiaohongshu"
			}
			nm["platform"] = plat
		case "device_mockup":
			if strings.TrimSpace(asString(nm["title"])) == "" {
				nm["title"] = "多设备样机与打包"
			}
			aspect := strings.TrimSpace(asString(nm["aspect"]))
			if aspect != "4:3" && aspect != "3:4" && aspect != "16:9" {
				aspect = "4:3"
			}
			nm["aspect"] = aspect
			backdrop := strings.ToLower(strings.TrimSpace(asString(nm["backdrop"])))
			if backdrop != "auto" && backdrop != "light" && backdrop != "dark" {
				backdrop = "auto"
			}
			nm["backdrop"] = backdrop
			packPreset := strings.ToLower(strings.TrimSpace(asString(nm["packPreset"])))
			if packPreset != "classic" && packPreset != "creator" && packPreset != "ultrawide" {
				packPreset = "classic"
			}
			nm["packPreset"] = packPreset
			resTier := strings.ToLower(strings.TrimSpace(asString(nm["resolutionTier"])))
			if resTier != "1k" && resTier != "2k" && resTier != "4k" {
				resTier = "2k"
			}
			nm["resolutionTier"] = resTier
		case "custom_node":
			spec := customNodeSpecFromMap(nm)
			for k, v := range customNodeSpecToMap(spec) {
				nm[k] = v
			}
			delete(nm, "spec")
		}

		cleanNodes = append(cleanNodes, nm)
		nodeByID[id] = nm
	}

	if len(cleanNodes) == 0 {
		return nil, nil
	}

	cleanNodes, nodeByID = foldPerThemeReferenceNodes(cleanNodes, nodeByID)
	cleanNodes, nodeByID, rawEdges = splitMultiCharacterReferenceNodes(cleanNodes, nodeByID, rawEdges)

	cleanEdges := rewireAndValidateArchitectEdges(cleanNodes, nodeByID, rawEdges, wfType)
	ensureNonOverlappingArchitectLayout(cleanNodes, nodeByID, cleanEdges)

	outNodes := make([]any, 0, len(cleanNodes))
	for _, n := range cleanNodes {
		outNodes = append(outNodes, n)
	}
	return outNodes, cleanEdges
}

var (
	reIPWordToken       = regexp.MustCompile(`(?i)(?:^|[^a-z])ip(?:$|[^a-z])`)
	reIPNameQuoted      = regexp.MustCompile(`(?i)[「『《“"']([\p{Han}A-Za-z0-9]{2,8}?)[」』》”"']\s*(?:这个|这款|这位|的)?(?:ip|角色|主角|人物|吉祥物|形象|人设|日常|连载|故事|系列)`)
	reIPNameBeforeRole  = regexp.MustCompile(`(?i)(?:名叫|叫做|叫作|叫|以|用)\s*[「『《“"']?([\p{Han}A-Za-z0-9]{2,8}?)[」』》”"']?\s*(?:这个|这款|这位|作为|当做|为|的)?(?:ip|主角|角色|人物|吉祥物|形象|卡通|人设)`)
	reIPNameAfterClause = regexp.MustCompile(`(?i)(?:ip|角色|主角|主人公|吉祥物|人设|虚拟形象|原创角色|卡通形象|萌宠)(?:名字|名称|名叫|叫做|叫作|叫|是|为|[:：\s「『《“"'])*([\p{Han}A-Za-z0-9]{2,10})`)
	reIPNameBeforeToken = regexp.MustCompile(`(?i)([\p{Han}A-Za-z0-9]{2,6}?)\s*(?:这个|这款|这位|的)?(?:ip|吉祥物|主角形象)`)
)

func cleanExtractedIPName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Cut at the earliest task/action boundary so "小灵通做一套职场" -> "小灵通".
	boundaries := []string{
		"这个", "这款", "这位", "批量", "连载", "系列", "日常", "故事", "图文", "小红书", "公众号",
		"笔记", "漫画", "漫剧", "表情包", "海报", "插画", "账号", "矩阵", "工作流", "参考图", "定妆",
		"形象", "角色", "主角", "设定", "视频", "做一", "画一", "写一", "拍一", "的", "做", "来", "去", "画", "和", "与", "在", "帮", "为",
	}
	for _, b := range boundaries {
		if idx := strings.Index(s, b); idx > 0 {
			head := strings.TrimSpace(s[:idx])
			if len([]rune(head)) >= 2 {
				s = head
			}
		}
	}
	// Strip leading connective words that may get glued in colloquial Chinese.
	for _, prefix := range []string{"叫", "名为", "叫做", "叫作", "是", "用", "以", "一个", "这个", "一只", "一位"} {
		if strings.HasPrefix(s, prefix) && len([]rune(s)) > len([]rune(prefix))+1 {
			s = strings.TrimPrefix(s, prefix)
		}
	}
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) < 2 || len(runes) > 8 {
		return ""
	}
	stop := map[string]bool{
		"一致": true, "一致性": true, "设定": true, "参考图": true, "参考": true,
		"系列": true, "形象": true, "故事": true, "画风": true, "工作流": true,
		"名字": true, "名称": true, "角色": true, "主角": true, "人物": true,
		"吉祥物": true, "模板": true, "风格": true, "长相": true, "小红书": true,
		"公众号": true, "图文": true, "漫画": true, "漫剧": true, "批量": true,
		"矩阵": true, "账号": true, "内容": true, "视频": true, "表情包": true,
		"海报": true, "插画": true, "设计": true, "打造": true, "创作": true,
		"一个": true, "这个": true, "那个": true, "自己": true, "自家": true,
		"品牌": true, "固定": true, "专属": true, "核心": true, "主要": true,
		"不同": true, "多个": true, "保持": true, "锁脸": true, "定妆": true,
		"三视图": true, "博主": true, "猫咪": true, "小猫": true, "小狗": true,
		"女生": true, "男生": true, "女孩": true, "男孩": true, "四季": true,
	}
	if stop[strings.ToLower(s)] || stop[s] {
		return ""
	}
	return s
}

// detectRequestedIPCharacter reports whether the user prompt asks for a named IP
// or recurring character-consistency workflow, and extracts the IP/character name when present.
func detectRequestedIPCharacter(prompt string) (bool, string) {
	s := strings.TrimSpace(prompt)
	if s == "" || wantsNoCharacterConsistency(s) {
		return false, ""
	}
	for _, re := range []*regexp.Regexp{reIPNameQuoted, reIPNameBeforeRole, reIPNameAfterClause, reIPNameBeforeToken} {
		if m := re.FindStringSubmatch(s); len(m) >= 2 {
			if name := cleanExtractedIPName(m[1]); name != "" {
				return true, name
			}
		}
	}
	if reIPWordToken.MatchString(s) {
		return true, ""
	}
	consistencyKeywords := []string{
		"角色一致", "人物一致", "形象一致", "保持一致", "保持角色", "锁脸",
		"固定角色", "固定人物", "固定形象", "固定主角", "吉祥物", "角色设定",
		"定妆", "三视图", "四视图", "人设", "主角", "同一角色", "同一个人", "角色参考图",
		"先出角色", "先画角色", "角色图", "先生成角色",
	}
	for _, kw := range consistencyKeywords {
		if strings.Contains(s, kw) {
			return true, ""
		}
	}
	return false, ""
}

func wantsGenerateCharacterFirst(prompt string) bool {
	s := strings.TrimSpace(prompt)
	if s == "" {
		return false
	}
	explicitGenerate := []string{"先出角色", "先画角色", "先生成角色", "先定妆", "角色定妆", "三视图", "四视图", "没有参考图", "还没有参考图", "还没角色图", "没有角色图"}
	for _, kw := range explicitGenerate {
		if strings.Contains(s, kw) {
			return true
		}
	}
	explicitUpload := []string{"已有参考图", "我有参考图", "上传", "截图", "用这张图", "用我的图", "现有参考图", "现成参考图", "已有角色图"}
	for _, kw := range explicitUpload {
		if strings.Contains(s, kw) {
			return false
		}
	}
	return true
}

// wantsNoCharacterConsistency reports whether the user explicitly excludes
// characters / IP / recurring figures from the workflow.
func wantsNoCharacterConsistency(prompt string) bool {
	p := strings.ToLower(strings.TrimSpace(prompt))
	if p == "" {
		return false
	}
	for _, kw := range []string{
		"不要人物", "不需要人物", "无需人物", "无人物", "不出现人物", "不画人物", "没有人物",
		"不要角色", "不需要角色", "无需角色", "无角色", "没有角色",
		"不要ip", "不需要ip", "无需ip", "无ip", "没有ip", "不带ip", "不用ip",
		"不要固定", "不需要固定", "无需固定", "无固定",
		"纯文字", "纯风景", "纯静物", "纯物品", "纯商品图", "只要文字",
	} {
		if strings.Contains(p, kw) {
			return true
		}
	}
	return false
}

func isGenericCharacterPlaceholder(note string) bool {
	n := strings.TrimSpace(note)
	if n == "" || utf8.RuneCountInString(n) < 10 {
		return true
	}
	for _, pat := range []string{
		"可补充外貌", "可补充特征描述", "可补充具体特征",
		"具体外貌与穿搭锚点", "具体外貌特征锚点", "角色五官发型与标志服饰锚点",
		"可一键生成定妆照", "可补充外貌穿搭并一键生成三视图",
	} {
		if strings.Contains(n, pat) {
			return true
		}
	}
	if strings.Contains(n, "保持") && strings.Contains(n, "五官") && strings.Contains(n, "一致") && utf8.RuneCountInString(n) <= 32 {
		return true
	}
	return false
}

// buildDetailedFallbackCharacterNote returns a concrete, drawable character
// description when the user requested an IP/character workflow but the model
// omitted details or returned a generic placeholder (#631).
func buildDetailedFallbackCharacterNote(ipName, combinedPrompt string) string {
	low := strings.ToLower(combinedPrompt + " " + ipName)
	var base string
	switch {
	case strings.Contains(low, "猫") || strings.Contains(low, "cat"):
		base = "拟人化圆润橘白短毛猫，圆溜溜琥珀大眼、粉嫩小鼻头、神态慵懒机灵，戴一条姜黄色针织小围巾，背着帆布小斜挎包，站姿自然生动"
	case strings.Contains(low, "狗") || strings.Contains(low, "柴犬") || strings.Contains(low, "犬") || strings.Contains(low, "dog"):
		base = "拟人化元气赤柴犬，立耳豆豆眉、弯眼咧嘴微笑、神态呆萌热情，身穿浅蓝色格子短袖衬衫配深棕小背带，脖间系红色波点方巾"
	case strings.Contains(low, "兔") || strings.Contains(low, "rabbit"):
		base = "拟人化软萌垂耳白兔，长而蓬松的微粉内耳、清澈圆眼、脸颊带淡淡腮红，身穿奶油黄针织背心与米白衬衫，手提藤编小提篮"
	case strings.Contains(low, "熊") || strings.Contains(low, "bear"):
		base = "拟人化憨厚暖棕小熊，圆耳短尾、温和笑眼、气质治愈可靠，身穿墨绿色工装背带裤内搭条纹长袖T恤，头戴米色报童帽"
	case strings.Contains(low, "咖啡") || strings.Contains(low, "烘") || strings.Contains(low, "甜品") || strings.Contains(low, "茶"):
		base = "25岁清爽文艺青年咖啡师，自然深棕齐肩微卷发、眉眼柔和、带亲切浅笑，身穿浅卡其亚麻围裙内搭米白宽松棉麻衬衫，挽起袖口，佩戴细框复古圆眼镜"
	case strings.Contains(low, "美食") || strings.Contains(low, "吃") || strings.Contains(low, "做饭") || strings.Contains(low, "探店") || strings.Contains(low, "厨"):
		base = "24岁元气热爱生活的年轻女生，高扎丸子头配轻盈碎刘海、圆润杏眼、表情明快有感染力，身穿暖杏色短款针织开衫配牛仔背带裤，胸前别一枚小小荷包蛋胸针"
	case strings.Contains(low, "穿搭") || strings.Contains(low, "时尚") || strings.Contains(low, "通勤") || strings.Contains(low, "美妆"):
		base = "26岁知性干练的都市女生，齐锁骨柔顺黑茶色直发、鹅蛋脸淡妆、神态从容自信，身穿燕麦色修身长风衣内搭米白高领针织与直筒浅蓝牛仔裤，佩戴小巧金色耳圈"
	case strings.Contains(low, "职场") || strings.Contains(low, "办公") || strings.Contains(low, "程序") || strings.Contains(low, "ai") || strings.Contains(low, "效率") || strings.Contains(low, "学习"):
		base = "26岁清爽耐看的年轻职场人，利落短黑发略带蓬松感、戴细金属框眼镜、眼神专注且带着轻松笑意，身穿雾霾蓝牛津纺衬衫配深灰休闲西裤，斜挎深棕皮质公文包"
	case strings.Contains(low, "古风") || strings.Contains(low, "国风") || strings.Contains(low, "汉服") || strings.Contains(low, "仙侠"):
		base = "20岁清雅温润的古风青年，乌黑长发半束于玉簪、眉目清朗、气质沉静洒脱，身穿天青色交领广袖长衫配月白暗纹中衣，腰系素白玉佩与青丝流苏"
	case strings.Contains(low, "旅行") || strings.Contains(low, "露营") || strings.Contains(low, "户外") || strings.Contains(low, "风景"):
		base = "25岁阳光爱旅行的年轻人，微乱自然深褐短发、笑容开朗、肤色健康，身穿卡其色防风冲锋衣内搭白色T恤与军绿工装裤，头戴藏青渔夫帽，颈挂一台复古胶片相机"
	case strings.Contains(low, "健身") || strings.Contains(low, "运动") || strings.Contains(low, "减脂") || strings.Contains(low, "瑜伽"):
		base = "25岁活力健康的年轻女性，利落高马尾自然黑发、五官明朗、神态自信有朝气，身穿低饱和豆沙绿修身运动背心与浅灰高腰瑜伽裤，手腕戴白色运动发圈"
	default:
		base = "25岁亲切有记忆点的年轻主角，蓬松深棕齐耳短发、圆润鹅蛋脸、眼神灵动带微笑、戴一副细框琥珀色圆眼镜，身穿暖米色针织开衫内搭白T恤与浅卡其休闲裤，胸前别一枚朱红色小徽章"
	}
	if name := strings.TrimSpace(ipName); name != "" {
		return fmt.Sprintf("IP「%s」：%s", name, base)
	}
	return base
}

func isCharacterReferenceNode(nm map[string]any) bool {
	if asString(nm["type"]) != "reference" {
		return false
	}
	if refs, _ := nm["refs"].([]any); len(refs) > 0 {
		return false
	}
	role := strings.TrimSpace(asString(nm["defaultRole"]))
	title := strings.TrimSpace(asString(nm["title"]))
	mode := strings.ToLower(strings.TrimSpace(asString(nm["sourceMode"])))
	return role == "角色长相" || mode == "generate" || strings.Contains(title, "角色定妆") || strings.Contains(title, "角色参考")
}

func stripCharacterReferenceNodes(rawNodes []any, rawEdges []any) ([]any, []any) {
	removed := map[string]bool{}
	keptNodes := make([]any, 0, len(rawNodes))
	for _, item := range rawNodes {
		nm, ok := item.(map[string]any)
		if !ok || nm == nil {
			keptNodes = append(keptNodes, item)
			continue
		}
		if isCharacterReferenceNode(nm) {
			if id := strings.TrimSpace(asString(nm["id"])); id != "" {
				removed[id] = true
			}
			continue
		}
		keptNodes = append(keptNodes, item)
	}
	if len(removed) == 0 {
		return rawNodes, rawEdges
	}
	keptEdges := make([]any, 0, len(rawEdges))
	for _, item := range rawEdges {
		em, ok := item.(map[string]any)
		if !ok || em == nil {
			keptEdges = append(keptEdges, item)
			continue
		}
		if removed[strings.TrimSpace(asString(em["from"]))] || removed[strings.TrimSpace(asString(em["to"]))] {
			continue
		}
		keptEdges = append(keptEdges, item)
	}
	return keptNodes, keptEdges
}

// ensureIPConsistencyInProposal adds a character-consistency reference node ONLY
// when the user explicitly requests an IP/character workflow (never hardcoded for
// plain Xiaohongshu notes), and removes accidental character-portrait nodes when
// the user explicitly excludes IP/characters (#631).
func ensureIPConsistencyInProposal(
	rawNodes []any,
	rawEdges []any,
	wfType string,
	combinedPrompt string,
) ([]any, []any) {
	if len(rawNodes) == 0 {
		return rawNodes, rawEdges
	}
	if wantsNoCharacterConsistency(combinedPrompt) {
		return stripCharacterReferenceNodes(rawNodes, rawEdges)
	}
	wantsIP, ipName := detectRequestedIPCharacter(combinedPrompt)
	// Even when the user did not trigger keyword detection, if the LLM itself
	// included a character reference node with a generic placeholder, upgrade its
	// description so it is never blank/boilerplate.
	for _, item := range rawNodes {
		nm, ok := item.(map[string]any)
		if !ok || nm == nil || !isCharacterReferenceNode(nm) {
			continue
		}
		if isGenericCharacterPlaceholder(asString(nm["defaultNote"])) {
			nm["defaultNote"] = buildDetailedFallbackCharacterNote(ipName, combinedPrompt)
		}
	}
	if !wantsIP {
		return rawNodes, rawEdges
	}
	genFirst := wantsGenerateCharacterFirst(combinedPrompt)
	portraitRatio := "16:9"
	portraitView := "three_view"
	if strings.Contains(combinedPrompt, "四视图") {
		portraitRatio = "16:9"
		portraitView = "four_view"
	} else if strings.Contains(combinedPrompt, "三视图") {
		portraitRatio = "16:9"
		portraitView = "three_view"
	} else if strings.Contains(combinedPrompt, "头像") {
		portraitRatio = "1:1"
		portraitView = "headshot"
	} else if strings.Contains(combinedPrompt, "全身") {
		portraitRatio = "3:4"
		portraitView = "full_body"
	}

	nodes := make([]map[string]any, 0, len(rawNodes)+1)
	nodeByID := make(map[string]map[string]any, len(rawNodes)+1)
	hasRef := false
	for _, item := range rawNodes {
		nm, ok := item.(map[string]any)
		if !ok || nm == nil {
			continue
		}
		id := asString(nm["id"])
		if asString(nm["type"]) == "reference" {
			hasRef = true
			if strings.TrimSpace(asString(nm["defaultRole"])) == "" {
				nm["defaultRole"] = "角色长相"
			}
			if isGenericCharacterPlaceholder(asString(nm["defaultNote"])) {
				nm["defaultNote"] = buildDetailedFallbackCharacterNote(ipName, combinedPrompt)
			}
			if genFirst && strings.TrimSpace(asString(nm["sourceMode"])) == "" {
				if refs, _ := nm["refs"].([]any); len(refs) == 0 {
					nm["sourceMode"] = "generate"
					if strings.TrimSpace(asString(nm["portraitRatio"])) == "" {
						nm["portraitRatio"] = portraitRatio
					}
					if strings.TrimSpace(asString(nm["portraitView"])) == "" {
						nm["portraitView"] = portraitView
					}
					if asIntCount(nm["portraitCount"], 0) == 0 {
						nm["portraitCount"] = 1
					}
				}
			}
			if asString(nm["sourceMode"]) == "generate" {
				pv := strings.TrimSpace(asString(nm["portraitView"]))
				if strings.Contains(combinedPrompt, "四视图") && !strings.Contains(combinedPrompt, "三视图") && (pv == "" || pv == "three_view") {
					nm["portraitRatio"] = "16:9"
					nm["portraitView"] = "four_view"
				}
			}
		}
		nodes = append(nodes, nm)
		nodeByID[id] = nm
	}

	refTitle := "固定角色参考图"
	if genFirst {
		refTitle = "第1步 · 角色定妆"
	}
	if ipName != "" {
		if genFirst {
			refTitle = fmt.Sprintf("第1步 · IP「%s」角色定妆", ipName)
		} else {
			refTitle = fmt.Sprintf("IP「%s」角色参考图", ipName)
		}
	}
	refNote := buildDetailedFallbackCharacterNote(ipName, combinedPrompt)
	buildRefIPNode := func(refID string) map[string]any {
		rn := map[string]any{
			"id":          refID,
			"type":        "reference",
			"title":       refTitle,
			"refMode":     "bundle",
			"defaultRole": "角色长相",
			"defaultNote": refNote,
			"refs":        []any{},
		}
		if genFirst {
			rn["sourceMode"] = "generate"
			rn["portraitRatio"] = portraitRatio
			rn["portraitView"] = portraitView
			rn["portraitCount"] = 1
		}
		return rn
	}

	modifiedGraph := false
	switch wfType {
	case "xhs_batch":
		var personaNode, runnerNode map[string]any
		for _, n := range nodes {
			switch asString(n["type"]) {
			case "persona":
				if personaNode == nil {
					personaNode = n
				}
			case "batch_runner":
				if runnerNode == nil {
					runnerNode = n
				}
			}
		}
		if personaNode != nil {
			if isGenericCharacterPlaceholder(asString(personaNode["ipDescription"])) {
				personaNode["ipDescription"] = buildDetailedFallbackCharacterNote(ipName, combinedPrompt)
			}
			if strings.TrimSpace(asString(personaNode["ipRefMode"])) == "" {
				personaNode["ipRefMode"] = "all"
			}
		}
		if runnerNode != nil && strings.TrimSpace(asString(runnerNode["ipRefMode"])) == "" {
			runnerNode["ipRefMode"] = "all"
		}
		if !hasRef && runnerNode != nil {
			refID := "ref_ip"
			for nodeByID[refID] != nil {
				refID += "_1"
			}
			refNode := buildRefIPNode(refID)
			nodes = append([]map[string]any{refNode}, nodes...)
			nodeByID[refID] = refNode
			rawEdges = append(rawEdges, map[string]any{
				"id":   "e_ref_ip_runner",
				"from": refID,
				"to":   asString(runnerNode["id"]),
			})
			modifiedGraph = true
		}

	case "novel_promo":
		if ipName != "" {
			for _, n := range nodes {
				if asString(n["type"]) != "novel_bible" {
					continue
				}
				chars, _ := n["characters"].([]any)
				if len(chars) == 0 {
					n["characters"] = []any{
						map[string]any{
							"id":         "char_ip_1",
							"name":       ipName,
							"role":       "主角",
							"scope":      "core",
							"appearance": buildDetailedFallbackCharacterNote(ipName, combinedPrompt),
						},
					}
				}
				break
			}
		}

	default: // custom_graph
		if !hasRef {
			var combineID, outputID, copyID string
			for _, n := range nodes {
				switch asString(n["type"]) {
				case "combine":
					if combineID == "" {
						combineID = asString(n["id"])
					}
				case "output":
					if outputID == "" {
						outputID = asString(n["id"])
					}
				case "copy":
					if copyID == "" {
						copyID = asString(n["id"])
					}
				}
			}
			if combineID != "" || outputID != "" {
				refID := "ref_ip"
				for nodeByID[refID] != nil {
					refID += "_1"
				}
				refNode := buildRefIPNode(refID)
				if genFirst {
					if pn := nodeByID["params"]; pn != nil && strings.TrimSpace(asString(pn["title"])) == "" {
						pn["title"] = "第2步 · 套图分镜参数"
					}
					if on := nodeByID[outputID]; on != nil && strings.TrimSpace(asString(on["title"])) == "" {
						on["title"] = "第3步 · 批量出套图"
					}
				}
				nodes = append([]map[string]any{refNode}, nodes...)
				nodeByID[refID] = refNode
				if combineID != "" {
					rawEdges = append(rawEdges, map[string]any{"id": "e_ref_ip_comb", "from": refID, "to": combineID})
				} else if outputID != "" {
					rawEdges = append(rawEdges, map[string]any{"id": "e_ref_ip_out", "from": refID, "to": outputID})
				}
				if copyID != "" {
					rawEdges = append(rawEdges, map[string]any{"id": "e_ref_ip_copy", "from": refID, "to": copyID})
				}
				modifiedGraph = true
			}
		}
	}

	if modifiedGraph {
		rawEdges = rewireAndValidateArchitectEdges(nodes, nodeByID, rawEdges, wfType)
		// Clear injected node coords so ensureNonOverlappingArchitectLayout computes crisp columns.
		ensureNonOverlappingArchitectLayout(nodes, nodeByID, rawEdges)
	}

	outNodes := make([]any, 0, len(nodes))
	for _, n := range nodes {
		outNodes = append(outNodes, n)
	}
	return outNodes, rawEdges
}

func rewireAndValidateArchitectEdges(
	nodes []map[string]any,
	nodeByID map[string]map[string]any,
	rawEdges []any,
	wfType string,
) []any {
	type rawPair struct {
		from string
		to   string
	}
	var initial []rawPair
	outgoing := make(map[string][]string)
	incoming := make(map[string][]string)

	for _, item := range rawEdges {
		em, ok := item.(map[string]any)
		if !ok || em == nil {
			continue
		}
		from := strings.TrimSpace(firstStr(asString(em["from"]), asString(em["source"])))
		to := strings.TrimSpace(firstStr(asString(em["to"]), asString(em["target"])))
		if from == "" || to == "" || from == to {
			continue
		}
		if nodeByID[from] == nil || nodeByID[to] == nil {
			continue
		}
		initial = append(initial, rawPair{from: from, to: to})
		outgoing[from] = append(outgoing[from], to)
		incoming[to] = append(incoming[to], from)
	}

	// Collect helper sets by node type.
	var combineIDs, outputIDs, copyIDs, postIDs, mockupIDs, feederIDs []string
	for _, n := range nodes {
		id := asString(n["id"])
		switch asString(n["type"]) {
		case "combine":
			combineIDs = append(combineIDs, id)
			feederIDs = append(feederIDs, id)
		case "output":
			outputIDs = append(outputIDs, id)
		case "copy":
			copyIDs = append(copyIDs, id)
		case "post":
			postIDs = append(postIDs, id)
		case "device_mockup":
			mockupIDs = append(mockupIDs, id)
		case "reference", "parameters", "parameter":
			feederIDs = append(feederIDs, id)
		}
	}

	findDownstreamSinks := func(startID string) []string {
		var sinks []string
		visited := map[string]bool{startID: true}
		queue := append([]string{}, outgoing[startID]...)
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if visited[cur] {
				continue
			}
			visited[cur] = true
			nt := asString(nodeByID[cur]["type"])
			switch nt {
			case "combine", "output", "copy", "batch_runner", "novel_director":
				sinks = append(sinks, cur)
				// If cur is output, also check if output was mistakenly wired to copy so ref reaches copy too!
				if nt == "output" {
					for _, nxt := range outgoing[cur] {
						if asString(nodeByID[nxt]["type"]) == "copy" && !visited[nxt] {
							sinks = append(sinks, nxt)
						}
					}
				}
			default:
				queue = append(queue, outgoing[cur]...)
			}
		}
		return sinks
	}

	var expanded []rawPair
	for _, p := range initial {
		fromType := asString(nodeByID[p.from]["type"])
		toType := asString(nodeByID[p.to]["type"])

		if isValidCanvasV2Edge(fromType, toType) {
			expanded = append(expanded, p)
			continue
		}

		// Case 1: LLM wired source -> parameters/parameter/reference (e.g. ref1 -> params).
		// Forward source directly to the downstream consumers of toNode!
		if (fromType == "reference" || fromType == "parameters" || fromType == "parameter") &&
			(toType == "parameters" || toType == "parameter" || toType == "reference") {
			sinks := findDownstreamSinks(p.to)
			if len(sinks) == 0 {
				if len(combineIDs) > 0 {
					sinks = combineIDs
				} else {
					sinks = append(append([]string{}, outputIDs...), copyIDs...)
				}
			}
			for _, sk := range sinks {
				if sk != p.from {
					expanded = append(expanded, rawPair{from: p.from, to: sk})
				}
			}
			continue
		}

		// Case 2: LLM wired output -> copy (linear chain params -> output -> copy -> post).
		// Copy needs upstream feeders (parameters / reference / combine), NOT output!
		if fromType == "output" && toType == "copy" {
			repaired := false
			for _, up := range incoming[p.from] {
				upType := asString(nodeByID[up]["type"])
				if isValidCanvasV2Edge(upType, "copy") {
					expanded = append(expanded, rawPair{from: up, to: p.to})
					repaired = true
				} else if upType == "parameters" || upType == "reference" || upType == "parameter" {
					expanded = append(expanded, rawPair{from: up, to: p.to})
					repaired = true
				}
			}
			if !repaired {
				for _, fd := range feederIDs {
					expanded = append(expanded, rawPair{from: fd, to: p.to})
				}
			}
			for _, pid := range postIDs {
				expanded = append(expanded, rawPair{from: p.from, to: pid})
			}
			continue
		}

		// Case 3: LLM wired copy -> output.
		if fromType == "copy" && toType == "output" {
			for _, up := range incoming[p.from] {
				if isValidCanvasV2Edge(asString(nodeByID[up]["type"]), "output") {
					expanded = append(expanded, rawPair{from: up, to: p.to})
				}
			}
			for _, pid := range postIDs {
				expanded = append(expanded, rawPair{from: p.from, to: pid})
			}
			continue
		}
	}

	// Auto-connect orphaned custom_graph nodes so generated workflows are always ready to run.
	if wfType == "" || wfType == "custom_graph" {
		hasIncoming := func(targetID string) bool {
			for _, ep := range expanded {
				if ep.to == targetID && isValidCanvasV2Edge(asString(nodeByID[ep.from]["type"]), asString(nodeByID[ep.to]["type"])) {
					return true
				}
			}
			return false
		}
		primaryFeeders := combineIDs
		if len(primaryFeeders) == 0 {
			for _, n := range nodes {
				nt := asString(n["type"])
				if nt == "parameters" || nt == "parameter" || nt == "reference" {
					primaryFeeders = append(primaryFeeders, asString(n["id"]))
				}
			}
		}
		for _, oid := range outputIDs {
			if !hasIncoming(oid) {
				for _, fd := range primaryFeeders {
					expanded = append(expanded, rawPair{from: fd, to: oid})
				}
			}
		}
		for _, cid := range copyIDs {
			if !hasIncoming(cid) {
				for _, fd := range primaryFeeders {
					expanded = append(expanded, rawPair{from: fd, to: cid})
				}
			}
		}
		for _, mid := range mockupIDs {
			if !hasIncoming(mid) && len(outputIDs) > 0 {
				expanded = append(expanded, rawPair{from: outputIDs[len(outputIDs)-1], to: mid})
			}
		}
		for _, pid := range postIDs {
			if len(mockupIDs) > 0 {
				for _, mid := range mockupIDs {
					expanded = append(expanded, rawPair{from: mid, to: pid})
				}
			} else {
				for _, oid := range outputIDs {
					expanded = append(expanded, rawPair{from: oid, to: pid})
				}
			}
			if len(copyIDs) > 0 {
				expanded = append(expanded, rawPair{from: copyIDs[0], to: pid})
			}
		}
	} else if wfType == "novel_promo" {
		// Ensure standard novel_promo pipeline nodes are wired in order if any edge was omitted.
		findFirstByType := func(nt string) string {
			for _, n := range nodes {
				if asString(n["type"]) == nt {
					return asString(n["id"])
				}
			}
			return ""
		}
		bookID := findFirstByType("novel_book")
		srcID := findFirstByType("novel_source")
		bibleID := findFirstByType("novel_bible")
		dirID := findFirstByType("novel_director")
		vidID := findFirstByType("novel_video")
		if bookID != "" && srcID != "" {
			expanded = append(expanded, rawPair{from: bookID, to: srcID})
		}
		if srcID != "" && bibleID != "" {
			expanded = append(expanded, rawPair{from: srcID, to: bibleID})
		}
		if srcID != "" && dirID != "" {
			expanded = append(expanded, rawPair{from: srcID, to: dirID})
		}
		if bibleID != "" && dirID != "" {
			expanded = append(expanded, rawPair{from: bibleID, to: dirID})
		}
		if dirID != "" && vidID != "" {
			expanded = append(expanded, rawPair{from: dirID, to: vidID})
		}
		if dirID != "" {
			for _, n := range nodes {
				if asString(n["type"]) == "reference" {
					expanded = append(expanded, rawPair{from: asString(n["id"]), to: dirID})
				}
			}
		}
	} else if wfType == "xhs_batch" {
		findFirstByType := func(nt string) string {
			for _, n := range nodes {
				if asString(n["type"]) == nt {
					return asString(n["id"])
				}
			}
			return ""
		}
		pID := findFirstByType("persona")
		tID := findFirstByType("topics")
		rID := findFirstByType("batch_runner")
		if pID != "" && tID != "" {
			expanded = append(expanded, rawPair{from: pID, to: tID})
		}
		if pID != "" && rID != "" {
			expanded = append(expanded, rawPair{from: pID, to: rID})
		}
		if tID != "" && rID != "" {
			expanded = append(expanded, rawPair{from: tID, to: rID})
		}
		if rID != "" {
			for _, n := range nodes {
				if asString(n["type"]) == "reference" {
					expanded = append(expanded, rawPair{from: asString(n["id"]), to: rID})
				}
			}
		}
	}

	// Final validation pass: port legality, deduplication, 1 copy per post, and DAG cycle guard.
	seenEdge := make(map[string]bool, len(expanded))
	postHasCopy := make(map[string]bool)
	adj := make(map[string][]string)

	createsCycle := func(from, to string) bool {
		stack := []string{to}
		visited := map[string]bool{}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if cur == from {
				return true
			}
			if visited[cur] {
				continue
			}
			visited[cur] = true
			stack = append(stack, adj[cur]...)
		}
		return false
	}

	out := make([]any, 0, len(expanded))
	for i, ep := range expanded {
		if ep.from == "" || ep.to == "" || ep.from == ep.to {
			continue
		}
		fn := nodeByID[ep.from]
		tn := nodeByID[ep.to]
		if fn == nil || tn == nil {
			continue
		}
		ft := asString(fn["type"])
		tt := asString(tn["type"])
		if !isValidCanvasV2Edge(ft, tt) {
			continue
		}
		key := ep.from + "->" + ep.to
		if seenEdge[key] {
			continue
		}
		if tt == "post" && ft == "copy" {
			if postHasCopy[ep.to] {
				continue
			}
		}
		if createsCycle(ep.from, ep.to) {
			continue
		}
		seenEdge[key] = true
		if tt == "post" && ft == "copy" {
			postHasCopy[ep.to] = true
		}
		adj[ep.from] = append(adj[ep.from], ep.to)
		out = append(out, map[string]any{
			"id":   fmt.Sprintf("e_%d", i+1),
			"from": ep.from,
			"to":   ep.to,
		})
	}
	return out
}

func ensureNonOverlappingArchitectLayout(
	nodes []map[string]any,
	nodeByID map[string]map[string]any,
	edges []any,
) {
	if len(nodes) == 0 {
		return
	}
	needsRelayout := false
	coords := make([][2]float64, len(nodes))
	for i, n := range nodes {
		x, okX := asCoordFloat(n["x"])
		y, okY := asCoordFloat(n["y"])
		if !okX || !okY {
			needsRelayout = true
			break
		}
		coords[i] = [2]float64{x, y}
	}

	if !needsRelayout {
		for i := 0; i < len(nodes) && !needsRelayout; i++ {
			_, hi := architectNodeDefaultSize(asString(nodes[i]["type"]))
			for j := i + 1; j < len(nodes); j++ {
				_, hj := architectNodeDefaultSize(asString(nodes[j]["type"]))
				minGapY := float64(hi)
				if coords[i][1] > coords[j][1] {
					minGapY = float64(hj)
				}
				if minGapY < 180 {
					minGapY = 180
				}
				if math.Abs(coords[i][0]-coords[j][0]) < 260 && math.Abs(coords[i][1]-coords[j][1]) < minGapY {
					needsRelayout = true
					break
				}
			}
		}
	}

	if !needsRelayout {
		for _, item := range edges {
			em, ok := item.(map[string]any)
			if !ok {
				continue
			}
			fn := nodeByID[asString(em["from"])]
			tn := nodeByID[asString(em["to"])]
			if fn == nil || tn == nil {
				continue
			}
			fx, _ := asCoordFloat(fn["x"])
			tx, _ := asCoordFloat(tn["x"])
			if fx+120 > tx {
				needsRelayout = true
				break
			}
		}
	}

	if !needsRelayout {
		return
	}

	// Compute topological column depth so every wire flows cleanly left-to-right.
	inMap := make(map[string][]string)
	for _, item := range edges {
		em, ok := item.(map[string]any)
		if !ok {
			continue
		}
		from := asString(em["from"])
		to := asString(em["to"])
		if from != "" && to != "" {
			inMap[to] = append(inMap[to], from)
		}
	}

	depth := make(map[string]int, len(nodes))
	var calcDepth func(id string, seen map[string]bool) int
	calcDepth = func(id string, seen map[string]bool) int {
		if d, ok := depth[id]; ok {
			return d
		}
		if seen[id] {
			return 0
		}
		seen[id] = true
		best := 0
		for _, up := range inMap[id] {
			cand := calcDepth(up, seen) + 1
			if cand > best {
				best = cand
			}
		}
		depth[id] = best
		return best
	}
	for _, n := range nodes {
		calcDepth(asString(n["id"]), map[string]bool{})
	}

	// Track nodes that feed another mid-stage node (e.g. out_draft -> ref_master -> out_suite)
	// so multi-stage pipelines keep their earlier stage column instead of being pushed rightward.
	outMap := make(map[string][]string)
	for _, item := range edges {
		em, ok := item.(map[string]any)
		if !ok {
			continue
		}
		from := asString(em["from"])
		to := asString(em["to"])
		if from != "" && to != "" {
			outMap[from] = append(outMap[from], to)
		}
	}
	isMidStageOutput := func(id string) bool {
		for _, nxt := range outMap[id] {
			if tn := nodeByID[nxt]; tn != nil {
				switch asString(tn["type"]) {
				case "reference", "parameters", "combine", "custom_node":
					return true
				}
			}
		}
		return false
	}

	// Align terminal output & copy into the same generation column, and place post right after them.
	genDepth := 0
	for _, n := range nodes {
		id := asString(n["id"])
		nt := asString(n["type"])
		if (nt == "output" && !isMidStageOutput(id)) || nt == "copy" || nt == "batch_runner" || nt == "novel_director" {
			if depth[id] > genDepth {
				genDepth = depth[id]
			}
		}
	}
	if genDepth < 1 && len(nodes) > 1 {
		genDepth = 1
	}
	for _, n := range nodes {
		id := asString(n["id"])
		nt := asString(n["type"])
		if (nt == "output" && !isMidStageOutput(id)) || nt == "copy" || nt == "batch_runner" || nt == "novel_director" {
			if depth[id] < genDepth {
				depth[id] = genDepth
			}
		}
	}
	maxVisualDepth := genDepth
	for _, n := range nodes {
		id := asString(n["id"])
		if asString(n["type"]) == "device_mockup" {
			if depth[id] <= genDepth {
				depth[id] = genDepth + 1
			}
			if depth[id] > maxVisualDepth {
				maxVisualDepth = depth[id]
			}
		}
	}
	for _, n := range nodes {
		id := asString(n["id"])
		nt := asString(n["type"])
		if nt == "post" || nt == "novel_video" {
			if depth[id] <= maxVisualDepth {
				depth[id] = maxVisualDepth + 1
			}
		}
	}

	cols := make(map[int][]map[string]any)
	var colKeys []int
	for _, n := range nodes {
		c := depth[asString(n["id"])]
		if _, exists := cols[c]; !exists {
			colKeys = append(colKeys, c)
		}
		cols[c] = append(cols[c], n)
	}
	sort.Ints(colKeys)

	curX := 36
	for _, c := range colKeys {
		colNodes := cols[c]
		maxW := 300
		curY := 52
		if len(colNodes) == 1 && asString(colNodes[0]["type"]) == "post" && c > 0 && len(cols[c-1]) > 1 {
			curY = 176
		}
		for _, n := range colNodes {
			w, h := architectNodeDefaultSize(asString(n["type"]))
			n["x"] = curX
			n["y"] = curY
			if w > maxW {
				maxW = w
			}
			curY += h + 34
		}
		curX += maxW + 88
	}
}
