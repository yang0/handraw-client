package server

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"
)

type canvasArchitectExistingGraph struct {
	DocID string `json:"docId,omitempty"`
	Name  string `json:"name,omitempty"`
	Nodes []any  `json:"nodes"`
	Edges []any  `json:"edges"`
}

func (g *canvasArchitectExistingGraph) hasNodes() bool {
	return g != nil && len(g.Nodes) > 0
}

// deepCloneJSONVal performs a clean JSON-compatible deep copy of maps and slices
// so existing canvas payloads are never mutated in place.
func deepCloneJSONVal(v any) any {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return v
	}
	return out
}

func deepCloneMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	if cloned, ok := deepCloneJSONVal(m).(map[string]any); ok && cloned != nil {
		return cloned
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func isNonEmptyAssetValue(v any) bool {
	if v == nil {
		return false
	}
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val) != ""
	case []any:
		return len(val) > 0
	case []string:
		for _, s := range val {
			if strings.TrimSpace(s) != "" {
				return true
			}
		}
		return false
	case map[string]any:
		return len(val) > 0
	default:
		return true
	}
}

// summarizeExistingGraphForPrompt builds a compact (<1.5KB) structural digest of an existing
// canvas so the LLM understands every node's ID, type, config, and user assets without
// wasting tokens on huge novel chapters or reference image arrays.
func summarizeExistingGraphForPrompt(existing *canvasArchitectExistingGraph) string {
	if !existing.hasNodes() {
		return ""
	}
	var sb strings.Builder
	canvasName := strings.TrimSpace(existing.Name)
	if canvasName == "" {
		canvasName = "未命名画布"
	}
	sb.WriteString(fmt.Sprintf("画布名称：「%s」\n现有节点（共 %d 个）：\n", canvasName, len(existing.Nodes)))
	for i, raw := range existing.Nodes {
		nm, ok := raw.(map[string]any)
		if !ok || nm == nil {
			continue
		}
		id := firstStr(strings.TrimSpace(asString(nm["id"])), fmt.Sprintf("node_%d", i+1))
		nt := strings.TrimSpace(asString(nm["type"]))
		title := strings.TrimSpace(asString(nm["title"]))

		var attrs []string
		for _, k := range []string{"novelTitle", "style", "style1", "layout", "ratio", "narrativePov", "adaptStyle", "formatStrategy", "narratorVoiceId", "bgmMood", "platform", "tone", "niche", "packPreset", "aspect", "backdrop", "resolutionTier", "runtime", "outputKind"} {
			if val := strings.TrimSpace(asString(nm[k])); val != "" {
				attrs = append(attrs, fmt.Sprintf("%s=%s", k, firstNRunes(val, 24)))
			}
		}
		if nt == "custom_node" {
			if cf := asAnySlice(nm["fields"]); len(cf) > 0 {
				attrs = append(attrs, fmt.Sprintf("控件字段=%d个", len(cf)))
			}
		}
		if fields, ok := nm["fields"].(map[string]any); ok {
			if prompts := coerceStringCandidates(fields["prompt"]); len(prompts) > 0 && prompts[0] != "" {
				attrs = append(attrs, fmt.Sprintf("prompts=%d条(首条:%s)", len(prompts), firstNRunes(prompts[0], 22)))
			}
			if ratios := coerceStringCandidates(fields["ratio"]); len(ratios) > 0 {
				attrs = append(attrs, "ratio="+strings.Join(ratios, ","))
			}
			if styles := coerceStyleCandidates(fields["style1"]); len(styles) > 0 {
				attrs = append(attrs, fmt.Sprintf("styles=%d款", len(styles)))
			}
		}

		// User asset indicators (must be preserved!)
		if txt := firstStr(asString(nm["novelText"]), asString(nm["rawText"])); strings.TrimSpace(txt) != "" {
			attrs = append(attrs, fmt.Sprintf("已有小说原文=%d字", utf8.RuneCountInString(txt)))
		}
		if eps := asAnySlice(nm["episodes"]); len(eps) > 0 {
			attrs = append(attrs, fmt.Sprintf("已拆解分集=%d集", len(eps)))
		}
		if chars := asAnySlice(nm["characters"]); len(chars) > 0 {
			attrs = append(attrs, fmt.Sprintf("已有圣经角色=%d人", len(chars)))
		}
		if bid := strings.TrimSpace(asString(nm["batchId"])); bid != "" {
			attrs = append(attrs, "已有出图批次="+bid)
		}
		if refs := asAnySlice(nm["refs"]); len(refs) > 0 {
			attrs = append(attrs, fmt.Sprintf("已挂载参考图=%d张", len(refs)))
		}
		if items := asAnySlice(nm["items"]); len(items) > 0 {
			attrs = append(attrs, fmt.Sprintf("已有选题=%d条", len(items)))
		}
		if rid := strings.TrimSpace(asString(nm["runId"])); rid != "" {
			attrs = append(attrs, "已有出图记录="+rid)
		}

		detail := ""
		if len(attrs) > 0 {
			detail = " [" + strings.Join(attrs, "；") + "]"
		}
		sb.WriteString(fmt.Sprintf("  %d. id=%q type=%q title=%q%s\n", i+1, id, nt, title, detail))
	}

	if len(existing.Edges) > 0 {
		var edgeStrs []string
		for _, er := range existing.Edges {
			em, ok := er.(map[string]any)
			if !ok || em == nil {
				continue
			}
			f := strings.TrimSpace(firstStr(asString(em["from"]), asString(em["source"])))
			t := strings.TrimSpace(firstStr(asString(em["to"]), asString(em["target"])))
			if f != "" && t != "" {
				edgeStrs = append(edgeStrs, f+" -> "+t)
			}
		}
		if len(edgeStrs) > 0 {
			sb.WriteString("现有连线：" + strings.Join(edgeStrs, "，") + "\n")
		}
	}
	return sb.String()
}

func buildCanvasRefactorPromptSection(existing *canvasArchitectExistingGraph) string {
	if !existing.hasNodes() {
		return ""
	}
	digest := summarizeExistingGraphForPrompt(existing)
	return fmt.Sprintf(`
### 【重要：当前处于「已有画布无损整改模式」】
用户正在对一张**已经存在的画布**提出修改或升级需求（例如补接缺失的下游节点、增加参考图节点、调整画幅比例或参数等）。
当前画布真实结构如下：
%s
整改铁律（必须严格遵守）：
1. **原样保留既有节点 ID**：对于保留或微调的既有节点，输出 JSON 中的 "id" 必须与上方现有节点的 id 完全一致（例如原画布节点叫 "novel_dir1" 或 "nd_123"，你输出的该节点 id 也必须是它），以便系统 100%% 无损继承该节点内的小说原文、分集、角色三视图、参考图和批次数据！你无需在 JSON 中重复抄写长篇 novelText / episodes / characters / refs 数组，后端会按 id 自动无损合并。
2. **严禁擅自删减现有节点**：除非用户明确要求「删除/去掉/重做某个节点」，否则**必须完整保留上方所有现有节点与原有合理连线**，在此基础上新增节点、补齐连线或修改对应配置属性！
3. **常见升级规则**：
   - 若用户想为旧版小说推文画布「接上视频生成 / 漫剧视频 / 配音合成节点」：保留全部既有小说节点，在下游新增 {"id":"novel_video1","type":"novel_video","title":"5. 漫剧视频合成","narratorVoiceId":"zh_male_dayi_saturn_bigtts","dialogueEnabled":true,"bgmMood":"auto","sfxEnabled":true,"atmosphereMode":"auto","subtitleStyle":"none"}，并连接 <现有novel_director的id> -> "novel_video1"！
   - 若用户想为旧版小说画布「补上小说导入与管理节点」：新增 {"id":"novel_book1","type":"novel_book","title":"1. 小说导入与管理"}，并连接 "novel_book1" -> <现有novel_source的id>。
   - 若用户想在自由画布「增加参考图节点」：新增 {"id":"ref_new","type":"reference","title":"参考图素材","refMode":"bundle"}，并联连接到现有 output（及 copy）。
   - 若用户想在自由画布「增加文案与笔记节点」：新增 copy 与 post 节点，将现有 parameters/reference 连接到 copy，并将现有 output 与 copy 汇入 post。
4. **一角一节点铁律（适用于所有工作流）**：不管修改哪种工作流，只要涉及多个常驻角色，**每个角色必须拥有自己独立的角色定妆节点**（custom_graph/xhs_batch 中为各自独立的 reference 节点并联直连下游，novel_promo 中为 novel_bible.characters 中各自独立的角色卡片），**绝对不能**多个角色混用一个定妆节点；每个角色定妆节点默认设 sourceMode:"generate"、portraitRatio:"16:9"、portraitView:"three_view" 或 "four_view"。
`, digest)
}

func userExplicitlyWantsNodeRemoval(prompt string) bool {
	for _, kw := range []string{"删", "去掉", "移除", "不要", "取消", "精简", "清空", "重做", "重搭", "推倒", "全部换", "重新搭"} {
		if strings.Contains(prompt, kw) {
			return true
		}
	}
	return false
}

func userExplicitlyWantsStyleChange(prompt string) bool {
	low := strings.ToLower(prompt)
	for _, kw := range []string{"画风", "风格", "style", "fa-", "水墨", "彩铅", "油画", "水彩", "赛博", "吉卜力", "国风"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func userExplicitlyWantsPromptRewrite(prompt string) bool {
	for _, kw := range []string{"改写分镜", "重写分镜", "重拆", "改写画面", "修改画面", "重写提示词", "换个主题", "加几张", "拆成", "增加分镜"} {
		if strings.Contains(prompt, kw) {
			return true
		}
	}
	return false
}

type architectCandidateDoc struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	UpdatedAt    string `json:"updatedAt,omitempty"`
	NodeCount    int    `json:"nodeCount"`
	WorkflowType string `json:"workflowType"`
	Hint         string `json:"hint,omitempty"`
}

func promptReferencesSavedCanvas(prompt string) bool {
	for _, kw := range []string{
		"之前", "以前", "上次", "刚才", "现有", "已有", "原有", "旧画布", "老画布",
		"做过的", "做好的", "那张画布", "这张画布", "整改", "改造", "升级画布",
		"补上", "补接", "接上", "接个", "没有接", "没接", "漏了", "修改画布",
	} {
		if strings.Contains(prompt, kw) {
			return true
		}
	}
	return false
}

// resolveSavedCanvasFromPrompt checks whether a blank-canvas user prompt is actually asking
// to refactor a previously saved canvas (e.g. "之前我做了小说推文，没有接视频生成节点，现在想接了").
// Returns:
// - matchedGraph != nil when one clear saved canvas matches;
// - candidates (len >= 2) when multiple saved canvases match ambiguously so the UI can let the user pick.
func (s *Server) resolveSavedCanvasFromPrompt(combinedPrompt string) (*canvasArchitectExistingGraph, []architectCandidateDoc) {
	if s == nil || s.DB == nil {
		return nil, nil
	}
	docs, err := s.DB.ListDocs("canvas", false)
	if err != nil || len(docs) == 0 {
		return nil, nil
	}

	hasRefIntent := promptReferencesSavedCanvas(combinedPrompt)
	lowPrompt := strings.ToLower(combinedPrompt)
	wantsNovel := strings.Contains(combinedPrompt, "小说") || strings.Contains(combinedPrompt, "推文") ||
		strings.Contains(combinedPrompt, "漫剧") || strings.Contains(combinedPrompt, "条漫") || strings.Contains(combinedPrompt, "圣经")
	wantsVideo := strings.Contains(combinedPrompt, "视频") || strings.Contains(lowPrompt, "tts") || strings.Contains(combinedPrompt, "配音")
	wantsBatch := strings.Contains(combinedPrompt, "批量") || strings.Contains(combinedPrompt, "选题") || strings.Contains(combinedPrompt, "博主")

	type scoredDoc struct {
		graph *canvasArchitectExistingGraph
		cand  architectCandidateDoc
		score int
	}
	var scored []scoredDoc

	for idx, d := range docs {
		var rawData map[string]any
		if len(d.Data) == 0 || json.Unmarshal(d.Data, &rawData) != nil {
			continue
		}
		nodes := asAnySlice(rawData["nodes"])
		if len(nodes) == 0 {
			continue
		}
		edges := asAnySlice(rawData["edges"])
		wfType := inferArchitectWorkflowType(nodes)

		hasVideo := false
		hasBook := false
		novelTitle := ""
		for _, nr := range nodes {
			nm, _ := nr.(map[string]any)
			if nm == nil {
				continue
			}
			nt := asString(nm["type"])
			if nt == "novel_video" {
				hasVideo = true
			}
			if nt == "novel_book" {
				hasBook = true
			}
			if novelTitle == "" {
				novelTitle = strings.TrimSpace(asString(nm["novelTitle"]))
			}
		}

		sc := 0
		cleanName := strings.TrimSpace(d.Name)
		if cleanName != "" && cleanName != "未命名画布" && strings.Contains(combinedPrompt, cleanName) {
			sc += 120
		}
		if novelTitle != "" && novelTitle != "小说推文企划" && strings.Contains(combinedPrompt, novelTitle) {
			sc += 110
		}

		if !hasRefIntent && sc < 100 {
			continue
		}

		if hasRefIntent {
			sc += 10
		}
		if wantsNovel && wfType == "novel_promo" {
			sc += 45
			if wantsVideo && !hasVideo {
				sc += 40
			}
		} else if wantsVideo && wfType == "novel_promo" && !hasVideo {
			sc += 45
		}
		if wantsBatch && wfType == "xhs_batch" {
			sc += 45
		}
		// Slight recency bonus (docs are already sorted DESC by updated_at).
		if idx == 0 {
			sc += 4
		} else if idx < 3 {
			sc += 2
		}

		hint := fmt.Sprintf("%d 个节点", len(nodes))
		if wfType == "novel_promo" {
			if !hasVideo {
				hint = fmt.Sprintf("小说推文 · %d 节点（待接入视频合成）", len(nodes))
			} else if !hasBook {
				hint = fmt.Sprintf("小说推文 · %d 节点（待补小说书库）", len(nodes))
			} else {
				hint = fmt.Sprintf("小说漫剧全链路 · %d 节点", len(nodes))
			}
		} else if wfType == "xhs_batch" {
			hint = fmt.Sprintf("小红书批量矩阵 · %d 节点", len(nodes))
		}

		if sc > 0 {
			scored = append(scored, scoredDoc{
				graph: &canvasArchitectExistingGraph{
					DocID: d.ID,
					Name:  firstStr(cleanName, novelTitle, "已有画布"),
					Nodes: nodes,
					Edges: edges,
				},
				cand: architectCandidateDoc{
					ID:           d.ID,
					Name:         firstStr(cleanName, novelTitle, d.ID),
					UpdatedAt:    d.UpdatedAt,
					NodeCount:    len(nodes),
					WorkflowType: wfType,
					Hint:         hint,
				},
				score: sc,
			})
		}
	}

	if len(scored) == 0 {
		return nil, nil
	}
	// Sort descending by score (stable order keeps updated_at DESC tie-breaking).
	for i := 1; i < len(scored); i++ {
		cur := scored[i]
		j := i - 1
		for j >= 0 && scored[j].score < cur.score {
			scored[j+1] = scored[j]
			j--
		}
		scored[j+1] = cur
	}

	if len(scored) == 1 {
		return scored[0].graph, nil
	}
	// Clear single winner if named explicitly or substantially outscores runner-up.
	if scored[0].score >= 100 || scored[0].score-scored[1].score >= 25 {
		return scored[0].graph, nil
	}

	// Multiple ambiguous candidates -> return up to 5 candidates so user can pick with 1 click!
	maxCands := 5
	if len(scored) < maxCands {
		maxCands = len(scored)
	}
	cands := make([]architectCandidateDoc, 0, maxCands)
	for i := 0; i < maxCands; i++ {
		cands = append(cands, scored[i].cand)
	}
	return nil, cands
}

func isSingletonPipelineNodeType(nt string) bool {
	switch nt {
	case "novel_book", "novel_source", "novel_bible", "novel_director", "novel_video",
		"persona", "topics", "batch_runner", "combine", "output", "copy", "post", "device_mockup":
		return true
	default:
		return false
	}
}

// protectedUserAssetKeys lists heavy or runtime-bound fields on existing nodes that must NEVER
// be wiped or overwritten by LLM placeholder data during a workflow refactor.
var protectedUserAssetKeys = map[string]bool{
	"bookId":               true,
	"projectId":            true,
	"batchId":              true,
	"runId":                true,
	"novelText":            true,
	"rawText":              true,
	"episodes":             true,
	"characters":           true,
	"props":                true,
	"scenes":               true,
	"refs":                 true,
	"avatarRef":            true,
	"chaptersMeta":         true,
	"chapterCount":         true,
	"totalRunes":           true,
	"selectedChapterIdx":   true,
	"selectedStartChapter": true,
	"selectedEndChapter":   true,
	"selectedEpisodeIdx":   true,
	"copyText":             true,
	"copyTitle":            true,
	"copyTags":             true,
	"selectedImages":       true,
	"publishedAt":          true,
	"mockupPath":           true,
	"aiDeskPath":           true,
	"lastOutput":           true,
}

func mergeSingleExistingNode(existingNode, proposedNode map[string]any, combinedPrompt string) (map[string]any, bool) {
	merged := deepCloneMap(existingNode)
	beforeSnap := deepCloneMap(existingNode)
	nodeType := asString(existingNode["type"])
	keepExistingStyle := !userExplicitlyWantsStyleChange(combinedPrompt)

	for k, pv := range proposedNode {
		if k == "id" || k == "type" || k == "x" || k == "y" {
			continue
		}
		if protectedUserAssetKeys[k] {
			if !isNonEmptyAssetValue(merged[k]) && isNonEmptyAssetValue(pv) {
				merged[k] = pv
			}
			continue
		}
		if (k == "style" || k == "style1") && keepExistingStyle && isNonEmptyAssetValue(merged[k]) {
			continue
		}
		if nodeType == "topics" && k == "items" {
			if isNonEmptyAssetValue(merged["items"]) && !strings.Contains(combinedPrompt, "选题") {
				continue
			}
			if !isNonEmptyAssetValue(pv) {
				continue
			}
		}
		if nodeType == "parameters" && k == "fields" {
			exFields, _ := merged["fields"].(map[string]any)
			prFields, _ := pv.(map[string]any)
			if exFields != nil && prFields != nil {
				nextFields := deepCloneMap(exFields)
				for fk, fv := range prFields {
					if fk == "refs" && isNonEmptyAssetValue(nextFields["refs"]) {
						continue
					}
					if fk == "style1" && keepExistingStyle && isNonEmptyAssetValue(nextFields["style1"]) && len(coerceStyleCandidates(fv)) <= 1 {
						continue
					}
					if fk == "prompt" {
						exPrompts := coerceStringCandidates(nextFields["prompt"])
						prPrompts := coerceStringCandidates(fv)
						hasRealEx := len(exPrompts) > 0 && strings.TrimSpace(exPrompts[0]) != ""
						hasRealPr := len(prPrompts) > 0 && strings.TrimSpace(prPrompts[0]) != ""
						if !hasRealPr || (hasRealEx && !userExplicitlyWantsPromptRewrite(combinedPrompt)) {
							continue
						}
					}
					if isNonEmptyAssetValue(fv) {
						nextFields[fk] = fv
					}
				}
				merged["fields"] = nextFields
				continue
			}
		}
		if k == "fieldOrder" && nodeType == "parameters" {
			if fieldsMap, ok := merged["fields"].(map[string]any); ok {
				order := make([]string, 0, len(fieldsMap))
				seen := map[string]bool{}
				for _, rk := range coerceStringCandidates(pv) {
					if validCanvasParamFieldSet[rk] && !seen[rk] {
						if _, ex := fieldsMap[rk]; ex {
							seen[rk] = true
							order = append(order, rk)
						}
					}
				}
				for _, fk := range validCanvasParamFieldsOrder {
					if !seen[fk] {
						if _, ex := fieldsMap[fk]; ex {
							seen[fk] = true
							order = append(order, fk)
						}
					}
				}
				merged["fieldOrder"] = order
				continue
			}
		}
		if k == "title" {
			// Keep user's custom title unless it was empty or only numbering shifted cleanly.
			exTitle := strings.TrimSpace(asString(merged["title"]))
			prTitle := strings.TrimSpace(asString(pv))
			if exTitle == "" && prTitle != "" {
				merged["title"] = prTitle
			}
			continue
		}
		if isNonEmptyAssetValue(pv) {
			merged[k] = pv
		} else if _, isBool := pv.(bool); isBool {
			merged[k] = pv
		}
	}

	changed := !reflect.DeepEqual(beforeSnap, merged)
	return merged, changed
}

// mergeArchitectProposalWithExisting reconciles an AI/fallback proposal against the existing
// canvas graph so all existing node IDs, user assets, coordinates, and omitted nodes are safely
// preserved, and computes per-node diff badges ("kept" | "updated" | "added").
func mergeArchitectProposalWithExisting(
	existing *canvasArchitectExistingGraph,
	prop *canvasArchitectProposal,
	combinedPrompt string,
	defaultStyle string,
) *canvasArchitectProposal {
	if !existing.hasNodes() || prop == nil || len(prop.Nodes) == 0 {
		return prop
	}

	existingNodes := make([]map[string]any, 0, len(existing.Nodes))
	existingByID := make(map[string]map[string]any, len(existing.Nodes))
	for _, raw := range existing.Nodes {
		nm, ok := raw.(map[string]any)
		if !ok || nm == nil {
			continue
		}
		cloned := deepCloneMap(nm)
		canonType, _ := canonicalArchitectNodeType(asString(cloned["type"]), cloned)
		if canonType != "" {
			cloned["type"] = canonType
		}
		id := strings.TrimSpace(asString(cloned["id"]))
		if id == "" {
			continue
		}
		existingNodes = append(existingNodes, cloned)
		existingByID[id] = cloned
	}
	if len(existingNodes) == 0 {
		return prop
	}

	proposedMaps := make([]map[string]any, 0, len(prop.Nodes))
	for _, raw := range prop.Nodes {
		if nm, ok := raw.(map[string]any); ok && nm != nil {
			proposedMaps = append(proposedMaps, deepCloneMap(nm))
		}
	}

	matchedExisting := make(map[string]bool)
	propToExistingID := make(map[int]string)
	idRemap := make(map[string]string)

	// Pass 1: exact ID + compatible type match.
	for idx, pn := range proposedMaps {
		pid := strings.TrimSpace(asString(pn["id"]))
		if ex := existingByID[pid]; ex != nil && asString(ex["type"]) == asString(pn["type"]) {
			matchedExisting[pid] = true
			propToExistingID[idx] = pid
		}
	}

	// Pass 2: singleton pipeline node type match (e.g. existing "nd_abc" matched to proposed "novel_dir1").
	for idx, pn := range proposedMaps {
		if _, already := propToExistingID[idx]; already {
			continue
		}
		pt := asString(pn["type"])
		if !isSingletonPipelineNodeType(pt) {
			continue
		}
		for _, ex := range existingNodes {
			exID := asString(ex["id"])
			if matchedExisting[exID] {
				continue
			}
			if asString(ex["type"]) == pt {
				matchedExisting[exID] = true
				propToExistingID[idx] = exID
				oldPID := strings.TrimSpace(asString(pn["id"]))
				if oldPID != "" && oldPID != exID {
					idRemap[oldPID] = exID
				}
				pn["id"] = exID
				break
			}
		}
	}

	allowRemoval := userExplicitlyWantsNodeRemoval(combinedPrompt)
	existingAsAny := make([]any, 0, len(existingNodes))
	for _, en := range existingNodes {
		existingAsAny = append(existingAsAny, en)
	}
	existingWF := inferArchitectWorkflowType(existingAsAny)

	mergedNodes := make([]map[string]any, 0, len(proposedMaps)+len(existingNodes))
	usedIDs := make(map[string]bool)
	statusByID := make(map[string]string)
	var addedIDs, updatedIDs []string
	keptCount := 0

	// If existing nodes were omitted WITHOUT user removal intent in the same workflow family,
	// retain them first in their existing order so nothing gets accidentally dropped!
	if !allowRemoval && existingWF == prop.WorkflowType {
		for _, ex := range existingNodes {
			exID := asString(ex["id"])
			if !matchedExisting[exID] {
				kept := deepCloneMap(ex)
				mergedNodes = append(mergedNodes, kept)
				usedIDs[exID] = true
				matchedExisting[exID] = true
				statusByID[exID] = "kept"
				keptCount++
			}
		}
	}

	for idx, pn := range proposedMaps {
		if exID, ok := propToExistingID[idx]; ok {
			exNode := existingByID[exID]
			merged, changed := mergeSingleExistingNode(exNode, pn, combinedPrompt)
			mergedNodes = append(mergedNodes, merged)
			usedIDs[exID] = true
			if changed {
				statusByID[exID] = "updated"
				updatedIDs = append(updatedIDs, exID)
			} else {
				statusByID[exID] = "kept"
				keptCount++
			}
			continue
		}

		// Brand-new node added by AI refactor!
		newID := strings.TrimSpace(asString(pn["id"]))
		if newID == "" || usedIDs[newID] || existingByID[newID] != nil {
			base := firstStr(newID, asString(pn["type"]))
			seq := 1
			cand := fmt.Sprintf("%s_%d", base, seq)
			for usedIDs[cand] || existingByID[cand] != nil {
				seq++
				cand = fmt.Sprintf("%s_%d", base, seq)
			}
			if newID != "" {
				idRemap[newID] = cand
			}
			newID = cand
			pn["id"] = newID
		}
		// Remove coordinates on newly added nodes if they collide with an existing node,
		// so smart relative placement below places them cleanly beside their connected neighbor.
		delete(pn, "x")
		delete(pn, "y")

		mergedNodes = append(mergedNodes, pn)
		usedIDs[newID] = true
		statusByID[newID] = "added"
		addedIDs = append(addedIDs, newID)
	}

	removedCount := 0
	for _, ex := range existingNodes {
		if !matchedExisting[asString(ex["id"])] {
			removedCount++
		}
	}

	// Combine existing valid edges (unless user asked to remove/rewire) with proposed remapped edges.
	combinedRawEdges := make([]any, 0, len(existing.Edges)+len(prop.Edges))
	if !allowRemoval {
		for _, er := range existing.Edges {
			em, ok := er.(map[string]any)
			if !ok || em == nil {
				continue
			}
			f := strings.TrimSpace(firstStr(asString(em["from"]), asString(em["source"])))
			t := strings.TrimSpace(firstStr(asString(em["to"]), asString(em["target"])))
			if usedIDs[f] && usedIDs[t] {
				combinedRawEdges = append(combinedRawEdges, map[string]any{
					"id":   asString(em["id"]),
					"from": f,
					"to":   t,
				})
			}
		}
	}
	for _, er := range prop.Edges {
		em, ok := er.(map[string]any)
		if !ok || em == nil {
			continue
		}
		f := strings.TrimSpace(firstStr(asString(em["from"]), asString(em["source"])))
		t := strings.TrimSpace(firstStr(asString(em["to"]), asString(em["target"])))
		if mapped, ok := idRemap[f]; ok {
			f = mapped
		}
		if mapped, ok := idRemap[t]; ok {
			t = mapped
		}
		if usedIDs[f] && usedIDs[t] {
			combinedRawEdges = append(combinedRawEdges, map[string]any{
				"from": f,
				"to":   t,
			})
		}
	}

	// Place newly added nodes relative to their connected existing neighbors before running layout validation.
	positionAddedNodesBesideNeighbors(mergedNodes, combinedRawEdges, statusByID)

	rawAnyNodes := make([]any, 0, len(mergedNodes))
	for _, mn := range mergedNodes {
		rawAnyNodes = append(rawAnyNodes, mn)
	}
	cleanNodes, cleanEdges := sanitizeArchitectProposalGraph(rawAnyNodes, combinedRawEdges, prop.WorkflowType, defaultStyle)

	// Re-Preserve Existing Edge IDs where possible so existing wires don't needlessly re-animate!
	existingEdgeIDByPair := make(map[string]string, len(existing.Edges))
	for _, er := range existing.Edges {
		if em, ok := er.(map[string]any); ok && em != nil {
			f := strings.TrimSpace(firstStr(asString(em["from"]), asString(em["source"])))
			t := strings.TrimSpace(firstStr(asString(em["to"]), asString(em["target"])))
			eid := strings.TrimSpace(asString(em["id"]))
			if f != "" && t != "" && eid != "" {
				existingEdgeIDByPair[f+"->"+t] = eid
			}
		}
	}
	for _, er := range cleanEdges {
		if em, ok := er.(map[string]any); ok && em != nil {
			pair := asString(em["from"]) + "->" + asString(em["to"])
			if oldEID, ok := existingEdgeIDByPair[pair]; ok {
				em["id"] = oldEID
			}
		}
	}

	// Sort novel_promo pipeline nodes in canonical topological order so previews read 1 -> 2 -> 3 -> 4 -> 5!
	if prop.WorkflowType == "novel_promo" {
		orderRank := map[string]int{
			"novel_book":     1,
			"novel_source":   2,
			"novel_bible":    3,
			"novel_director": 4,
			"novel_video":    5,
		}
		// Simple stable insertion sort by canonical pipeline stage.
		for i := 1; i < len(cleanNodes); i++ {
			cur, _ := cleanNodes[i].(map[string]any)
			curR := orderRank[asString(cur["type"])]
			if curR == 0 {
				curR = 50
			}
			j := i - 1
			for j >= 0 {
				prev, _ := cleanNodes[j].(map[string]any)
				prevR := orderRank[asString(prev["type"])]
				if prevR == 0 {
					prevR = 50
				}
				if prevR <= curR {
					break
				}
				cleanNodes[j+1] = cleanNodes[j]
				j--
			}
			cleanNodes[j+1] = cur
		}
	}

	preview := buildArchitectNodePreview(cleanNodes)
	for i := range preview {
		st := statusByID[preview[i].ID]
		if st == "" {
			st = "kept"
		}
		preview[i].DiffStatus = st
	}

	existingTitle := strings.TrimSpace(existing.Name)
	finalTitle := prop.Title
	if existingTitle != "" && existingTitle != "未命名画布" {
		finalTitle = existingTitle
	}

	var summaryParts []string
	if len(addedIDs) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("新增 %d 个节点", len(addedIDs)))
	}
	if len(updatedIDs) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("调整 %d 个节点配置", len(updatedIDs)))
	}
	if removedCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("移除 %d 个节点", removedCount))
	}
	if keptCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("无损保留 %d 个原有节点及数据", keptCount))
	}
	summary := strings.Join(summaryParts, " · ")
	if prop.Summary != "" && !strings.Contains(prop.Summary, "保留") {
		summary = summary + "｜" + prop.Summary
	}

	prop.Title = finalTitle
	prop.Summary = summary
	prop.IsRefactor = true
	prop.TargetDocID = strings.TrimSpace(existing.DocID)
	prop.AddedCount = len(addedIDs)
	prop.UpdatedCount = len(updatedIDs)
	prop.KeptCount = keptCount
	prop.RemovedCount = removedCount
	prop.AddedNodeIDs = addedIDs
	prop.UpdatedNodeIDs = updatedIDs
	prop.NodePreview = preview
	prop.Nodes = cleanNodes
	prop.Edges = cleanEdges
	return prop
}

func positionAddedNodesBesideNeighbors(nodes []map[string]any, rawEdges []any, statusByID map[string]string) {
	byID := make(map[string]map[string]any, len(nodes))
	maxRightX := 36.0
	baseY := 52.0
	hasBaseY := false
	for _, n := range nodes {
		id := asString(n["id"])
		byID[id] = n
		if x, ok := asCoordFloat(n["x"]); ok {
			w, _ := architectNodeDefaultSize(asString(n["type"]))
			if x+float64(w) > maxRightX {
				maxRightX = x + float64(w)
			}
		}
		if y, ok := asCoordFloat(n["y"]); ok && !hasBaseY {
			baseY = y
			hasBaseY = true
		}
	}

	for _, n := range nodes {
		id := asString(n["id"])
		if statusByID[id] != "added" {
			continue
		}
		if _, hasX := asCoordFloat(n["x"]); hasX {
			continue
		}
		// Check if it connects FROM an existing positioned upstream node -> place to the right!
		var upNode, downNode map[string]any
		for _, er := range rawEdges {
			em, _ := er.(map[string]any)
			if em == nil {
				continue
			}
			f := asString(em["from"])
			t := asString(em["to"])
			if t == id && byID[f] != nil {
				if _, ok := asCoordFloat(byID[f]["x"]); ok {
					upNode = byID[f]
					break
				}
			}
			if f == id && byID[t] != nil {
				if _, ok := asCoordFloat(byID[t]["x"]); ok {
					downNode = byID[t]
				}
			}
		}
		if upNode != nil {
			ux, _ := asCoordFloat(upNode["x"])
			uy, _ := asCoordFloat(upNode["y"])
			uw, _ := architectNodeDefaultSize(asString(upNode["type"]))
			candX := ux + float64(uw) + 44
			candY := uy
			if asString(n["type"]) == "copy" {
				candY = uy + 290
			}
			n["x"] = int(candX)
			n["y"] = int(candY)
			w, _ := architectNodeDefaultSize(asString(n["type"]))
			if candX+float64(w) > maxRightX {
				maxRightX = candX + float64(w)
			}
			continue
		}
		if downNode != nil {
			dx, _ := asCoordFloat(downNode["x"])
			dy, _ := asCoordFloat(downNode["y"])
			nw, _ := architectNodeDefaultSize(asString(n["type"]))
			candX := dx - float64(nw) - 44
			if candX < 24 {
				// Shift existing nodes rightward so upstream node fits cleanly at x=24 without overlapping!
				shift := (24 - candX) + 16
				for _, other := range nodes {
					if ox, ok := asCoordFloat(other["x"]); ok {
						other["x"] = int(ox + shift)
					}
				}
				candX = 24
			}
			candY := dy
			if asString(n["type"]) == "reference" {
				candY = dy + 280
			}
			n["x"] = int(candX)
			n["y"] = int(candY)
			continue
		}
		n["x"] = int(maxRightX + 44)
		n["y"] = int(baseY)
		w, _ := architectNodeDefaultSize(asString(n["type"]))
		maxRightX += float64(w) + 44
	}
}

// buildLocalCanvasRefactorFallback deterministically refactors an existing canvas when
// offline or when no remote LLM is configured, and supplies context-aware diagnostic suggestions.
func (s *Server) buildLocalCanvasRefactorFallback(
	ctx context.Context,
	existing *canvasArchitectExistingGraph,
	userTexts []string,
	combinedPrompt string,
) map[string]any {
	nodes := make([]map[string]any, 0, len(existing.Nodes))
	hasType := make(map[string]map[string]any)
	for _, raw := range existing.Nodes {
		nm, ok := raw.(map[string]any)
		if !ok || nm == nil {
			continue
		}
		cloned := deepCloneMap(nm)
		ct, _ := canonicalArchitectNodeType(asString(cloned["type"]), cloned)
		if ct != "" {
			cloned["type"] = ct
		}
		nodes = append(nodes, cloned)
		if ct != "" && hasType[ct] == nil {
			hasType[ct] = cloned
		}
	}
	edges := make([]any, 0, len(existing.Edges))
	for _, er := range existing.Edges {
		if em, ok := er.(map[string]any); ok && em != nil {
			edges = append(edges, deepCloneMap(em))
		}
	}

	rawAny := make([]any, 0, len(nodes))
	for _, n := range nodes {
		rawAny = append(rawAny, n)
	}
	wfType := inferArchitectWorkflowType(rawAny)
	low := strings.ToLower(combinedPrompt)

	wantsVideo := strings.Contains(combinedPrompt, "视频") || strings.Contains(combinedPrompt, "漫剧合成") ||
		strings.Contains(low, "tts") || strings.Contains(combinedPrompt, "配音") || strings.Contains(combinedPrompt, "有声") ||
		strings.Contains(combinedPrompt, "火山") || strings.Contains(combinedPrompt, "第5") || strings.Contains(combinedPrompt, "第五")
	wantsBook := strings.Contains(combinedPrompt, "小说导入") || strings.Contains(combinedPrompt, "书库") ||
		strings.Contains(combinedPrompt, "全本") || strings.Contains(combinedPrompt, "章节管理")
	wantsUpgradeAll := strings.Contains(combinedPrompt, "升级") || strings.Contains(combinedPrompt, "补齐") || strings.Contains(combinedPrompt, "完整")
	wantsRef := strings.Contains(combinedPrompt, "参考图") || strings.Contains(combinedPrompt, "垫图") ||
		strings.Contains(combinedPrompt, "锁脸") || strings.Contains(combinedPrompt, "截图") || strings.Contains(combinedPrompt, "角色图")
	wantsCopy := strings.Contains(combinedPrompt, "文案") || strings.Contains(combinedPrompt, "笔记") ||
		strings.Contains(combinedPrompt, "小红书") || strings.Contains(combinedPrompt, "公众号")
	wantsRemove := userExplicitlyWantsNodeRemoval(combinedPrompt)

	var wantedRatio string
	switch {
	case strings.Contains(low, "9:16") || strings.Contains(combinedPrompt, "竖屏"):
		wantedRatio = "9:16"
	case strings.Contains(low, "16:9") || strings.Contains(combinedPrompt, "横版"):
		wantedRatio = "16:9"
	case strings.Contains(low, "1:1") || strings.Contains(combinedPrompt, "方图"):
		wantedRatio = "1:1"
	case strings.Contains(low, "3:4"):
		wantedRatio = "3:4"
	case strings.Contains(low, "4:3"):
		wantedRatio = "4:3"
	}

	var wantedPov string
	if strings.Contains(combinedPrompt, "第一人称") {
		wantedPov = "first_person"
	} else if strings.Contains(combinedPrompt, "第三人称") {
		wantedPov = "third_person"
	} else if strings.Contains(combinedPrompt, "对话视角") {
		wantedPov = "dialogue"
	}

	mutated := false
	var actionNotes []string

	// Handle explicit node removal first when requested.
	if wantsRemove {
		var removeTypes map[string]bool
		switch {
		case strings.Contains(combinedPrompt, "视频"):
			removeTypes = map[string]bool{"novel_video": true}
		case strings.Contains(combinedPrompt, "文案"):
			removeTypes = map[string]bool{"copy": true}
		case strings.Contains(combinedPrompt, "笔记"):
			removeTypes = map[string]bool{"post": true}
		case strings.Contains(combinedPrompt, "参考图"):
			removeTypes = map[string]bool{"reference": true}
		case strings.Contains(combinedPrompt, "导入") || strings.Contains(combinedPrompt, "书库"):
			removeTypes = map[string]bool{"novel_book": true}
		}
		if len(removeTypes) > 0 {
			filtered := make([]map[string]any, 0, len(nodes))
			removedIDs := map[string]bool{}
			for _, n := range nodes {
				if removeTypes[asString(n["type"])] {
					removedIDs[asString(n["id"])] = true
					mutated = true
					continue
				}
				filtered = append(filtered, n)
			}
			if mutated {
				nodes = filtered
				nextEdges := make([]any, 0, len(edges))
				for _, er := range edges {
					em, _ := er.(map[string]any)
					if em == nil {
						continue
					}
					if !removedIDs[asString(em["from"])] && !removedIDs[asString(em["to"])] {
						nextEdges = append(nextEdges, em)
					}
				}
				edges = nextEdges
				actionNotes = append(actionNotes, "已移除指定节点并清理关联连线")
			}
		}
	}

	if !wantsRemove {
		// Upgrade Novel Promo workflow!
		if wfType == "novel_promo" || wantsVideo || wantsBook {
			if (wantsBook || wantsUpgradeAll) && hasType["novel_book"] == nil && hasType["novel_source"] != nil {
				bookTitle := firstStr(asString(hasType["novel_source"]["novelTitle"]), existing.Name)
				nb := map[string]any{
					"id":         "novel_book1",
					"type":       "novel_book",
					"title":      "1. 小说导入与管理",
					"novelTitle": bookTitle,
					"eraSpec":    asString(hasType["novel_source"]["eraSpec"]),
				}
				nodes = append([]map[string]any{nb}, nodes...)
				hasType["novel_book"] = nb
				edges = append(edges, map[string]any{"from": "novel_book1", "to": asString(hasType["novel_source"]["id"])})
				mutated = true
				actionNotes = append(actionNotes, "补接上游「1. 小说导入与管理」节点")
			}
			if (wantsVideo || wantsUpgradeAll) && hasType["novel_video"] == nil {
				if hasType["novel_director"] == nil {
					nd := map[string]any{
						"id":             "novel_dir1",
						"type":           "novel_director",
						"title":          "4. 漫画推文导演台",
						"formatStrategy": "hybrid_promo",
						"styleStrategy":  "single",
						"layout":           "SB-002",
						"comicGraphicText": true,
						"comicNarration":   true,
						"comicBubble":      true,
						"ratio":          firstStr(wantedRatio, "3:4"),
						"gateMode":       "plan_first",
					}
					nodes = append(nodes, nd)
					hasType["novel_director"] = nd
					if hasType["novel_source"] != nil {
						edges = append(edges, map[string]any{"from": asString(hasType["novel_source"]["id"]), "to": "novel_dir1"})
					}
					if hasType["novel_bible"] != nil {
						edges = append(edges, map[string]any{"from": asString(hasType["novel_bible"]["id"]), "to": "novel_dir1"})
					}
				}
				dirID := asString(hasType["novel_director"]["id"])
				nv := map[string]any{
					"id":              "novel_video1",
					"type":            "novel_video",
					"title":           "5. 漫剧视频合成",
					"narratorVoiceId": "zh_male_dayi_saturn_bigtts",
					"dialogueEnabled": true,
					"bgmMood":         "auto",
					"sfxEnabled":      true,
					"atmosphereMode":  "auto",
					"subtitleStyle":   "none",
				}
				nodes = append(nodes, nv)
				hasType["novel_video"] = nv
				edges = append(edges, map[string]any{"from": dirID, "to": "novel_video1"})
				wfType = "novel_promo"
				mutated = true
				actionNotes = append(actionNotes, "在导演台下游接入「5. 漫剧视频合成」节点（支持火山多角色 TTS 与 9:16 分格视频）")
			} else if wantsVideo && hasType["novel_video"] != nil {
				// Already has novel_video; update its mood/voice if mentioned or confirm kept.
				if strings.Contains(combinedPrompt, "甜") || strings.Contains(combinedPrompt, "言情") || strings.Contains(combinedPrompt, "温柔") {
					hasType["novel_video"]["bgmMood"] = "warm_romance"
				} else if strings.Contains(combinedPrompt, "燃") || strings.Contains(combinedPrompt, "战斗") || strings.Contains(combinedPrompt, "修仙") {
					hasType["novel_video"]["bgmMood"] = "epic_battle"
				}
				mutated = true
				actionNotes = append(actionNotes, "已校验并更新「5. 漫剧视频合成」节点配置")
			}
		}

		// Add reference node to custom_graph / xhs_batch / novel_promo when requested.
		if wantsRef && hasType["reference"] == nil {
			refNode := map[string]any{
				"id":          "ref_added",
				"type":        "reference",
				"title":       "参考图素材",
				"refMode":     "bundle",
				"defaultRole": "角色长相",
				"refs":        []any{},
			}
			nodes = append([]map[string]any{refNode}, nodes...)
			hasType["reference"] = refNode
			for _, targetType := range []string{"output", "copy", "combine", "novel_director", "batch_runner"} {
				if tn := hasType[targetType]; tn != nil {
					edges = append(edges, map[string]any{"from": "ref_added", "to": asString(tn["id"])})
				}
			}
			mutated = true
			actionNotes = append(actionNotes, "新增「参考图素材」节点并连入下游出图节点")
		}

		// Add copy + post nodes to custom_graph when requested.
		if wantsCopy && wfType == "custom_graph" && hasType["copy"] == nil {
			plat := "xiaohongshu"
			if strings.Contains(combinedPrompt, "公众号") {
				plat = "wechat"
			}
			copyNode := map[string]any{
				"id":       "copy_added",
				"type":     "copy",
				"title":    "配图文案生成",
				"platform": plat,
				"tone":     "干货种草",
			}
			nodes = append(nodes, copyNode)
			hasType["copy"] = copyNode
			for _, srcType := range []string{"parameters", "parameter", "reference", "combine"} {
				if sn := hasType[srcType]; sn != nil {
					edges = append(edges, map[string]any{"from": asString(sn["id"]), "to": "copy_added"})
				}
			}
			if hasType["post"] == nil {
				postNode := map[string]any{
					"id":       "post_added",
					"type":     "post",
					"title":    "图文笔记",
					"platform": plat,
				}
				nodes = append(nodes, postNode)
				hasType["post"] = postNode
			}
			if pn := hasType["post"]; pn != nil {
				if outNode := hasType["output"]; outNode != nil {
					edges = append(edges, map[string]any{"from": asString(outNode["id"]), "to": asString(pn["id"])})
				}
				edges = append(edges, map[string]any{"from": "copy_added", "to": asString(pn["id"])})
			}
			mutated = true
			actionNotes = append(actionNotes, "接入「配图文案生成」与「图文笔记」组装节点")
		}

		// Apply ratio / POV parameter updates across existing nodes.
		if wantedRatio != "" {
			for _, n := range nodes {
				switch asString(n["type"]) {
				case "novel_director", "batch_runner":
					n["ratio"] = wantedRatio
					mutated = true
				case "persona":
					n["defaultRatio"] = wantedRatio
					mutated = true
				case "parameters":
					if fields, ok := n["fields"].(map[string]any); ok {
						fields["ratio"] = []string{wantedRatio}
						mutated = true
					}
				}
			}
			actionNotes = append(actionNotes, fmt.Sprintf("将画幅比例统一调整为 %s", wantedRatio))
		}
		if wantedPov != "" {
			for _, n := range nodes {
				switch asString(n["type"]) {
				case "novel_source", "novel_bible":
					n["narrativePov"] = wantedPov
					mutated = true
				}
			}
			actionNotes = append(actionNotes, "已同步更新叙事视角设定")
		}
	}

	// If user's prompt didn't specify a clear structural/parameter change yet, ask a tailored clarify question!
	if !mutated {
		quickOpts := suggestRefactorQuickOptions(hasType, wfType)
		return map[string]any{
			"status":       "clarify",
			"reply":        fmt.Sprintf("我已读取当前画布「%s」（共 %d 个节点，原有数据已锁定保护）。你想对工作流做哪项整改？可以直接点选下方快捷建议，或用大白话告诉我：", firstStr(existing.Name, "当前画布"), len(nodes)),
			"quickOptions": quickOpts,
			"proposal":     nil,
			"source":       "local",
		}
	}

	outAnyNodes := make([]any, 0, len(nodes))
	for _, n := range nodes {
		outAnyNodes = append(outAnyNodes, n)
	}
	propMap := map[string]any{
		"title":        firstStr(existing.Name, "升级后画布"),
		"summary":      strings.Join(actionNotes, "；"),
		"workflowType": wfType,
		"nodes":        outAnyNodes,
		"edges":        edges,
	}
	proposal := s.finalizeArchitectProposalWithExisting(ctx, combinedPrompt, propMap, existing)
	reply := fmt.Sprintf("已为「%s」准备好无损整改方案：%s。原有节点内的小说原文、设定与出图记录均完整保留，确认后立即增量应用到画布！",
		firstStr(existing.Name, proposal.Title), strings.Join(actionNotes, "；"))
	return map[string]any{
		"status":       "ready",
		"reply":        reply,
		"quickOptions": suggestRefactorQuickOptions(hasType, wfType),
		"proposal":     proposal,
		"source":       "local",
	}
}

func suggestRefactorQuickOptions(hasType map[string]map[string]any, wfType string) []string {
	var opts []string
	if wfType == "novel_promo" {
		if hasType["novel_video"] == nil {
			opts = append(opts, "接入「5. 漫剧视频合成」节点（火山多角色 TTS + 9:16 分格视频）")
		}
		if hasType["novel_book"] == nil {
			opts = append(opts, "补上「1. 小说导入与管理」全本书库节点")
		}
		opts = append(opts, "把漫剧出图比例改为 9:16 竖屏", "改为第三人称电影感叙事")
		if len(opts) > 4 {
			opts = opts[:4]
		}
		return opts
	}
	if wfType == "xhs_batch" {
		if hasType["reference"] == nil {
			opts = append(opts, "增加「参考图」节点固定博主 IP 形象")
		}
		opts = append(opts, "把默认画幅改为 3:4 竖版", "把默认画幅改为 9:16 全屏")
		return opts
	}
	if hasType["reference"] == nil {
		opts = append(opts, "增加「参考图」节点锁定角色/构图")
	}
	if hasType["copy"] == nil {
		opts = append(opts, "接入「文案生成 + 图文笔记」节点")
	}
	opts = append(opts, "把出图比例改为 9:16 竖屏", "把出图比例改为 16:9 横版")
	if len(opts) > 4 {
		opts = opts[:4]
	}
	return opts
}
