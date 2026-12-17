package server

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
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
		"reference", "parameters", "parameter", "combine", "output", "copy", "post":
		return t, ""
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

	// Sanitize per-theme exclusive reference hints & slots aligned to fields.prompt length.
	promptCount := 1
	if prompts, ok := cleanFields["prompt"].([]string); ok && len(prompts) > 0 {
		promptCount = len(prompts)
	}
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

	// Smart default mode: multi-page storyboard with 1-to-1 per-page layouts or per-page role hints
	// (and at most 1 style & 1 ratio) should pair sequentially ("zip") rather than exploding into N*N Cartesian pairs.
	styleLen := candidateSliceLen(cleanFields["style1"])
	layoutLen := candidateSliceLen(cleanFields["layout"])
	ratioLen := candidateSliceLen(cleanFields["ratio"])
	if promptCount > 1 && styleLen <= 1 && ratioLen <= 1 {
		if hasNonEmptyHint || layoutLen == promptCount {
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
	reThemeRefIndexArabic  = regexp.MustCompile(`(?:主题|分镜|场景|第)\s*([1-9]\d?)(?:\s*[页张幕组])?`)
	reThemeRefIndexOrdinal = regexp.MustCompile(`([1-9]\d?)\s*号(?:主题|分镜|场景|页)`)
	reThemeRefIndexChinese = regexp.MustCompile(`(?:主题|分镜|场景|第)\s*([一二三四五六七八九十])(?:\s*[页张幕组])?`)
)

func parsePerThemeRefIndex(title string) int {
	t := strings.TrimSpace(title)
	if t == "" {
		return 0
	}
	if m := reThemeRefIndexArabic.FindStringSubmatch(t); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			return n
		}
	}
	if m := reThemeRefIndexOrdinal.FindStringSubmatch(t); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			return n
		}
	}
	if m := reThemeRefIndexChinese.FindStringSubmatch(t); len(m) == 2 {
		cn := map[string]int{"一": 1, "二": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9, "十": 10}
		if n := cn[m[1]]; n > 0 {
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
		return fromType == "output" || fromType == "copy"
	case "combine", "output", "copy":
		switch fromType {
		case "reference", "parameters", "parameter", "combine":
			return true
		}
		return false
	default:
		// reference, parameters, parameter, persona have NO incoming port!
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
	case "topics", "copy", "novel_source", "novel_book":
		return 360, 290
	case "reference":
		return 340, 250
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
			if strings.TrimSpace(asString(nm["title"])) == "" {
				nm["title"] = "参考图"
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
		}

		cleanNodes = append(cleanNodes, nm)
		nodeByID[id] = nm
	}

	if len(cleanNodes) == 0 {
		return nil, nil
	}

	cleanNodes, nodeByID = foldPerThemeReferenceNodes(cleanNodes, nodeByID)

	cleanEdges := rewireAndValidateArchitectEdges(cleanNodes, nodeByID, rawEdges, wfType)
	ensureNonOverlappingArchitectLayout(cleanNodes, nodeByID, cleanEdges)

	outNodes := make([]any, 0, len(cleanNodes))
	for _, n := range cleanNodes {
		outNodes = append(outNodes, n)
	}
	return outNodes, cleanEdges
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
	var combineIDs, outputIDs, copyIDs, postIDs, feederIDs []string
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
		for _, pid := range postIDs {
			for _, oid := range outputIDs {
				expanded = append(expanded, rawPair{from: oid, to: pid})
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
			for j := i + 1; j < len(nodes); j++ {
				if math.Abs(coords[i][0]-coords[j][0]) < 260 && math.Abs(coords[i][1]-coords[j][1]) < 180 {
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

	// Align output & copy into the same generation column, and place post right after them.
	genDepth := 0
	for _, n := range nodes {
		id := asString(n["id"])
		nt := asString(n["type"])
		if nt == "output" || nt == "copy" || nt == "batch_runner" || nt == "novel_director" {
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
		if nt == "output" || nt == "copy" || nt == "batch_runner" || nt == "novel_director" {
			if depth[id] < genDepth {
				depth[id] = genDepth
			}
		}
	}
	for _, n := range nodes {
		id := asString(n["id"])
		nt := asString(n["type"])
		if nt == "post" || nt == "novel_video" {
			if depth[id] <= genDepth {
				depth[id] = genDepth + 1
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
