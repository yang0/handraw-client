package server

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/yang0/handraw-client/internal/resources"
)

type canvasStyleRecommendation struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason,omitempty"`
	Locked bool   `json:"locked,omitempty"`
}

var reCanvasStyleCodeMention = regexp.MustCompile(`(?i)\b(?:F[A-Z]-\d{3}|MY-S-\d{3}|CS-\d{3,}|S-\d{3,}|[A-Z]{2,4}-\d{3})\b`)

func isCanvasStyleLocked(st resources.Style) bool {
	return (st.Source == "exclusive" || st.Source == "community") && !st.Unlocked && !st.IsMine
}

func canvasStyleDisplayName(st resources.Style) string {
	return firstStr(strings.TrimSpace(st.NameZh), strings.TrimSpace(st.GenerationName), strings.TrimSpace(st.Reference), strings.TrimSpace(st.Number))
}

func mergedCanvasStyles(p *resources.Pack, snap communityCatalogSnapshot) []resources.Style {
	seen := map[string]bool{}
	var out []resources.Style
	for _, st := range snap.Styles {
		k := strings.ToUpper(strings.TrimSpace(st.Number))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, st)
	}
	if p != nil {
		for _, st := range p.Styles {
			k := strings.ToUpper(strings.TrimSpace(st.Number))
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, st)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out
}

func canvasStyleGroupCode(st resources.Style) string {
	if gc := strings.ToUpper(strings.TrimSpace(st.GroupCode)); gc != "" {
		return gc
	}
	if num := strings.ToUpper(strings.TrimSpace(st.Number)); len(num) >= 2 {
		if idx := strings.IndexByte(num, '-'); idx > 0 {
			return num[:idx]
		}
	}
	if g := strings.TrimSpace(st.Group); g != "" {
		if fields := strings.Fields(g); len(fields) > 0 {
			return strings.ToUpper(fields[0])
		}
	}
	return ""
}

type canvasStyleRule struct {
	promptKeys []string
	groups     []string
	traitKeys  []string
	reasonHint string
}

var canvasStyleAffinityRules = []canvasStyleRule{
	{
		promptKeys: []string{"咖啡", "书店", "日常", "家居", "生活", "小红书", "探店", "周末", "手账", "治愈", "温柔", "慢生活", "整理", "收纳", "午后"},
		groups:     []string{"FD", "FB", "FA"},
		traitKeys:  []string{"日系", "留白", "柔和", "治愈", "水彩", "粉彩", "低饱和", "温暖", "生活", "安静"},
		reasonHint: "温柔留白与生活气息，适配图文阅读节奏",
	},
	{
		promptKeys: []string{"国风", "古风", "水墨", "中式", "茶", "节气", "传统", "非遗", "山水", "诗词", "敦煌", "汉服", "书法", "东方", "春节", "中秋"},
		groups:     []string{"FE", "FB"},
		traitKeys:  []string{"国风", "水墨", "中国", "东方", "工笔", "传统", "宣纸", "墨线", "木刻", "民俗"},
		reasonHint: "东方笔墨与传统质感，契合国风题材氛围",
	},
	{
		promptKeys: []string{"3d", "黏土", "粘土", "毛毡", "盲盒", "手办", "公仔", "纸雕", "可爱", "萌宠", "吉祥物", "ip", "立体", "玩具"},
		groups:     []string{"FF", "FB"},
		traitKeys:  []string{"3d", "黏土", "毛毡", "纸雕", "盲盒", "立体", "圆润", "卡通", "毛绒", "触感"},
		reasonHint: "立体材质与圆润造型，角色和主体辨识度高",
	},
	{
		promptKeys: []string{"电商", "产品", "商业", "摄影", "科技", "数码", "汽车", "手表", "美妆", "护肤", "美食", "料理", "写实", "大片", "电影", "实拍", "包装", "品牌"},
		groups:     []string{"FI", "FC"},
		traitKeys:  []string{"摄影", "商业", "极简", "写实", "电影", "光影", "质感", "品牌", "自然主义", "产品"},
		reasonHint: "高级质感与真实光影，突出产品与场景细节",
	},
	{
		promptKeys: []string{"动漫", "二次元", "赛璐璐", "漫画", "赛博", "机甲", "游戏", "像素", "热血", "少年", "番剧", "复古动画"},
		groups:     []string{"FG", "FD"},
		traitKeys:  []string{"赛璐璐", "动漫", "动画", "赛博", "漫画", "游戏", "像素", "复古", "日漫"},
		reasonHint: "鲜明动画线条与情绪光影，故事张力强",
	},
	{
		promptKeys: []string{"海报", "封面", "科普", "信息图", "图解", "干货", "攻略", "避坑", "教程", "清单", "步骤", "对比", "职场", "效率", "商业思考", "复盘", "方法论"},
		groups:     []string{"FA", "FC", "FD"},
		traitKeys:  []string{"社论", "极简", "线描", "留白", "平面", "几何", "拼贴", "概念", "幽默", "清晰"},
		reasonHint: "简洁明快易排版，干货与标题层次清晰",
	},
	{
		promptKeys: []string{"童话", "绘本", "儿童", "绘本故事", "亲子", "动物", "森系", "奇幻", "旅行", "风景", "明信片", "海边", "日落", "自然"},
		groups:     []string{"FB", "FH", "FD"},
		traitKeys:  []string{"绘本", "水彩", "童话", "动物", "自然", "手绘", "温暖", "故事", "水粉", "彩铅"},
		reasonHint: "细腻绘本叙事感，色彩温润富有故事性",
	},
	{
		promptKeys: []string{"涂鸦", "油画", "厚涂", "蜡笔", "彩铅", "艺术", "先锋", "实验", "抽象", "展览", "复古", "爵士", "音乐"},
		groups:     []string{"FH", "FC", "FA"},
		traitKeys:  []string{"涂鸦", "厚涂", "油画", "蜡笔", "彩铅", "墨水", "拼贴", "肌理", "艺术", "即兴"},
		reasonHint: "笔触肌理鲜明，视觉情绪和艺术感突出",
	},
}

func extractExplicitStyleMentions(prompt string, styles []resources.Style) map[string]bool {
	mentioned := map[string]bool{}
	low := strings.ToLower(strings.TrimSpace(prompt))
	if low == "" {
		return mentioned
	}
	for _, m := range reCanvasStyleCodeMention.FindAllString(prompt, -1) {
		mentioned[strings.ToUpper(strings.TrimSpace(m))] = true
	}
	for _, st := range styles {
		code := strings.ToUpper(strings.TrimSpace(st.Number))
		if code == "" {
			continue
		}
		if strings.Contains(low, strings.ToLower(code)) {
			mentioned[code] = true
			continue
		}
		for _, nm := range []string{st.NameZh, st.GenerationName, st.Reference} {
			t := strings.ToLower(strings.TrimSpace(nm))
			if len([]rune(t)) >= 3 && strings.Contains(low, t) {
				mentioned[code] = true
				break
			}
		}
	}
	return mentioned
}

func buildCanvasStyleReason(st resources.Style, hint string) string {
	if strings.TrimSpace(hint) != "" {
		return strings.TrimSpace(hint)
	}
	raw := firstStr(strings.TrimSpace(st.Description), strings.TrimSpace(st.Traits))
	if raw != "" {
		parts := strings.FieldsFunc(raw, func(r rune) bool {
			return r == '。' || r == '；' || r == ';' || r == '\n'
		})
		if len(parts) > 0 {
			s := strings.TrimSpace(parts[0])
			if runes := []rune(s); len(runes) > 22 {
				s = string(runes[:21]) + "…"
			}
			if s != "" {
				return s
			}
		}
	}
	if g := strings.TrimSpace(st.GroupZh); g != "" {
		return g + "风格，适配当前画布主题"
	}
	return "笔触与质感贴合本次创作主题"
}

func recommendCanvasStylesLocally(prompt string, styles []resources.Style, limit int) []canvasStyleRecommendation {
	if limit <= 0 {
		limit = 3
	}
	if len(styles) == 0 {
		return nil
	}
	low := strings.ToLower(strings.TrimSpace(prompt))
	mentioned := extractExplicitStyleMentions(prompt, styles)

	type scored struct {
		st     resources.Style
		score  int
		reason string
		group  string
		locked bool
	}

	var matchedRules []canvasStyleRule
	for _, rule := range canvasStyleAffinityRules {
		for _, kw := range rule.promptKeys {
			if strings.Contains(low, kw) {
				matchedRules = append(matchedRules, rule)
				break
			}
		}
	}

	var candidates []scored
	for _, st := range styles {
		code := strings.ToUpper(strings.TrimSpace(st.Number))
		if code == "" {
			continue
		}
		locked := isCanvasStyleLocked(st)
		explicit := mentioned[code]
		if locked && !explicit {
			continue
		}
		grp := canvasStyleGroupCode(st)
		hay := strings.ToLower(strings.Join([]string{
			st.Number, st.NameZh, st.GenerationName, st.Reference,
			st.Group, st.GroupZh, st.Traits, st.Description, strings.Join(st.Tags, " "),
		}, " "))

		sc := 0
		bestReason := ""
		if explicit {
			sc += 1000
			bestReason = "与你指定的画风直接匹配"
		}
		if st.IsMine {
			sc += 2
		}
		for _, rule := range matchedRules {
			ruleScore := 0
			for gi, g := range rule.groups {
				if grp == g {
					ruleScore += 30 - gi*5
					break
				}
			}
			for _, tk := range rule.traitKeys {
				if strings.Contains(hay, strings.ToLower(tk)) {
					ruleScore += 8
				}
			}
			if ruleScore > 0 {
				sc += ruleScore
				if bestReason == "" {
					bestReason = rule.reasonHint
				}
			}
		}
		// Light tie-breaker for versatile, clean editorial/storybook defaults when prompt has few keywords.
		if sc == 0 {
			switch code {
			case "FA-036", "FD-002", "FB-003", "FA-002":
				sc = 12
			default:
				if grp == "FA" || grp == "FD" || grp == "FB" {
					sc = 6
				} else {
					sc = 2
				}
			}
		}
		// Slight preference for styles with richer Chinese traits/descriptions.
		if strings.TrimSpace(st.Traits) != "" || strings.TrimSpace(st.Description) != "" {
			sc += 2
		}
		candidates = append(candidates, scored{
			st:     st,
			score:  sc,
			reason: buildCanvasStyleReason(st, bestReason),
			group:  grp,
			locked: locked,
		})
	}

	// If every single style in catalog was somehow locked, fall back to all styles.
	if len(candidates) == 0 {
		for _, st := range styles {
			candidates = append(candidates, scored{
				st:     st,
				score:  1,
				reason: buildCanvasStyleReason(st, ""),
				group:  canvasStyleGroupCode(st),
				locked: isCanvasStyleLocked(st),
			})
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].st.Number < candidates[j].st.Number
	})

	// Pick top `limit` with group diversity so the user gets distinct aesthetic options.
	var picked []canvasStyleRecommendation
	usedIDs := map[string]bool{}
	usedGroups := map[string]bool{}
	for pass := 0; pass < 2 && len(picked) < limit; pass++ {
		for _, c := range candidates {
			if len(picked) >= limit {
				break
			}
			code := strings.ToUpper(strings.TrimSpace(c.st.Number))
			if usedIDs[code] {
				continue
			}
			if pass == 0 && len(picked) > 0 && c.group != "" && usedGroups[c.group] && c.score < 900 {
				continue
			}
			usedIDs[code] = true
			if c.group != "" {
				usedGroups[c.group] = true
			}
			picked = append(picked, canvasStyleRecommendation{
				ID:     c.st.Number,
				Name:   canvasStyleDisplayName(c.st),
				Reason: c.reason,
				Locked: c.locked,
			})
		}
	}
	return picked
}

func parseCanvasRecommendedStylesRaw(raw any) []canvasStyleRecommendation {
	list, ok := raw.([]any)
	if !ok {
		if strList, ok2 := raw.([]string); ok2 {
			out := make([]canvasStyleRecommendation, 0, len(strList))
			for _, s := range strList {
				if t := strings.TrimSpace(s); t != "" {
					out = append(out, canvasStyleRecommendation{ID: t})
				}
			}
			return out
		}
		if recList, ok3 := raw.([]canvasStyleRecommendation); ok3 {
			return append([]canvasStyleRecommendation(nil), recList...)
		}
		return nil
	}
	var out []canvasStyleRecommendation
	for _, it := range list {
		switch v := it.(type) {
		case string:
			if t := strings.TrimSpace(v); t != "" {
				out = append(out, canvasStyleRecommendation{ID: t})
			}
		case map[string]any:
			id := firstStr(strings.TrimSpace(asString(v["id"])), strings.TrimSpace(asString(v["code"])), strings.TrimSpace(asString(v["number"])), strings.TrimSpace(asString(v["style"])))
			reason := firstStr(strings.TrimSpace(asString(v["reason"])), strings.TrimSpace(asString(v["why"])), strings.TrimSpace(asString(v["note"])), strings.TrimSpace(asString(v["desc"])))
			name := firstStr(strings.TrimSpace(asString(v["name"])), strings.TrimSpace(asString(v["label"])))
			if id != "" {
				out = append(out, canvasStyleRecommendation{ID: id, Name: name, Reason: reason})
			}
		}
	}
	return out
}

func resolveCanvasStyleCode(raw string, p *resources.Pack, snap communityCatalogSnapshot, byCode map[string]resources.Style) (resources.Style, bool) {
	q := strings.TrimSpace(raw)
	if q == "" {
		return resources.Style{}, false
	}
	if st, ok := byCode[strings.ToUpper(q)]; ok {
		return st, true
	}
	if id, _ := matchStyleInPackWithSnap(p, snap, q); id != "" {
		if st, ok := byCode[strings.ToUpper(id)]; ok {
			return st, true
		}
	}
	return resources.Style{}, false
}

func applyValidatedStylesToNodes(
	nodes []any,
	p *resources.Pack,
	snap communityCatalogSnapshot,
	byCode map[string]resources.Style,
	mentioned map[string]bool,
	topRecID string,
	llmRecIDSet map[string]bool,
	preferTopRec bool,
) []string {
	var applied []string
	seenApplied := map[string]bool{}
	recordApplied := func(code string) {
		k := strings.ToUpper(code)
		if k == "" || seenApplied[k] {
			return
		}
		seenApplied[k] = true
		applied = append(applied, code)
	}

	cleanList := func(vals []string) []string {
		var out []string
		seen := map[string]bool{}
		for _, raw := range vals {
			st, ok := resolveCanvasStyleCode(raw, p, snap, byCode)
			if !ok {
				continue
			}
			codeUpper := strings.ToUpper(st.Number)
			if isCanvasStyleLocked(st) && !mentioned[codeUpper] {
				continue
			}
			if preferTopRec && topRecID != "" && len(vals) == 1 && !mentioned[codeUpper] && len(llmRecIDSet) > 0 && !llmRecIDSet[codeUpper] {
				// LLM returned curated recommendedStyles but forgot to replace the schema example in fields.style1.
				continue
			}
			if seen[codeUpper] {
				continue
			}
			seen[codeUpper] = true
			out = append(out, st.Number)
			recordApplied(st.Number)
		}
		if len(out) == 0 && topRecID != "" {
			out = []string{topRecID}
			recordApplied(topRecID)
		}
		return out
	}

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
			if rawStyle, exists := fields["style1"]; exists {
				vals, _ := toNonEmptyStringSlice(rawStyle)
				cleaned := cleanList(vals)
				if len(cleaned) > 0 {
					fields["style1"] = cleaned
				}
			}
		case "parameter":
			if asString(node["parameter"]) == "style1" {
				vals, _ := toNonEmptyStringSlice(node["values"])
				cleaned := cleanList(vals)
				if len(cleaned) > 0 {
					node["values"] = cleaned
				}
			}
		case "styles":
			if data, ok := node["data"].(map[string]any); ok {
				vals, _ := toNonEmptyStringSlice(data["items"])
				cleaned := cleanList(vals)
				if len(cleaned) > 0 {
					data["items"] = cleaned
				}
			}
		}
	}
	return applied
}

// enrichCanvasAssistantStyles validates/normalizes style1 across nodes against
// the merged pack + community catalog, avoids unrequested locked styles, and
// guarantees a curated recommendedStyles list with reasons (#258).
func (s *Server) enrichCanvasAssistantStyles(ctx context.Context, userPrompt string, resp map[string]any) map[string]any {
	if resp == nil {
		return resp
	}
	p := s.Pack()
	var snap communityCatalogSnapshot
	if s.Site != nil {
		snap = s.communityCatalog(ctx, false)
	}
	allStyles := mergedCanvasStyles(p, snap)
	if len(allStyles) == 0 {
		return resp
	}
	byCode := make(map[string]resources.Style, len(allStyles))
	for _, st := range allStyles {
		byCode[strings.ToUpper(strings.TrimSpace(st.Number))] = st
	}
	mentioned := extractExplicitStyleMentions(userPrompt, allStyles)
	localRecs := recommendCanvasStylesLocally(userPrompt, allStyles, 3)

	// Locate graph container (top-level or resp["raw"] map).
	target := resp
	isNestedRaw := false
	if _, hasNodes := resp["nodes"]; !hasNodes {
		if rv, ok := resp["raw"].(map[string]any); ok {
			target = rv
			isNestedRaw = true
		}
	}

	rawRecs := parseCanvasRecommendedStylesRaw(target["recommendedStyles"])
	if len(rawRecs) == 0 && isNestedRaw {
		rawRecs = parseCanvasRecommendedStylesRaw(resp["recommendedStyles"])
	}

	// Validate LLM-supplied recommendedStyles against real usable catalog.
	var validRecs []canvasStyleRecommendation
	seenRecs := map[string]bool{}
	llmRecIDSet := map[string]bool{}
	for _, rc := range rawRecs {
		st, ok := resolveCanvasStyleCode(rc.ID, p, snap, byCode)
		if !ok {
			continue
		}
		codeUpper := strings.ToUpper(st.Number)
		locked := isCanvasStyleLocked(st)
		if locked && !mentioned[codeUpper] {
			continue
		}
		if seenRecs[codeUpper] {
			continue
		}
		seenRecs[codeUpper] = true
		llmRecIDSet[codeUpper] = true
		validRecs = append(validRecs, canvasStyleRecommendation{
			ID:     st.Number,
			Name:   canvasStyleDisplayName(st),
			Reason: buildCanvasStyleReason(st, rc.Reason),
			Locked: locked,
		})
		if len(validRecs) >= 3 {
			break
		}
	}

	// Determine top recommendation ID for repairing missing/invalid/locked style1.
	topRecID := ""
	if len(validRecs) > 0 {
		topRecID = validRecs[0].ID
	} else if len(localRecs) > 0 {
		topRecID = localRecs[0].ID
	}

	// Validate and normalize style1 inside nodes.
	var appliedIDs []string
	if nodes, ok := target["nodes"].([]any); ok {
		appliedIDs = applyValidatedStylesToNodes(
			nodes, p, snap, byCode, mentioned, topRecID, llmRecIDSet, len(validRecs) > 0,
		)
	}

	// Ensure applied node styles appear first in recommendedStyles so UI reflects what's active.
	var finalRecs []canvasStyleRecommendation
	finalSeen := map[string]bool{}
	reasonByCode := map[string]string{}
	for _, rc := range validRecs {
		reasonByCode[strings.ToUpper(rc.ID)] = rc.Reason
	}
	for _, rc := range localRecs {
		k := strings.ToUpper(rc.ID)
		if reasonByCode[k] == "" {
			reasonByCode[k] = rc.Reason
		}
	}
	addFinal := func(st resources.Style, reason string) {
		k := strings.ToUpper(st.Number)
		if finalSeen[k] || len(finalRecs) >= 3 {
			return
		}
		finalSeen[k] = true
		finalRecs = append(finalRecs, canvasStyleRecommendation{
			ID:     st.Number,
			Name:   canvasStyleDisplayName(st),
			Reason: buildCanvasStyleReason(st, firstStr(reason, reasonByCode[k])),
			Locked: isCanvasStyleLocked(st),
		})
	}
	for _, id := range appliedIDs {
		if st, ok := byCode[strings.ToUpper(id)]; ok {
			addFinal(st, reasonByCode[strings.ToUpper(id)])
		}
	}
	for _, rc := range validRecs {
		if st, ok := byCode[strings.ToUpper(rc.ID)]; ok {
			addFinal(st, rc.Reason)
		}
	}
	for _, rc := range localRecs {
		if st, ok := byCode[strings.ToUpper(rc.ID)]; ok {
			addFinal(st, rc.Reason)
		}
	}

	if len(finalRecs) > 0 {
		resp["recommendedStyles"] = finalRecs
		if isNestedRaw {
			target["recommendedStyles"] = finalRecs
		}
	}
	return resp
}

func (s *Server) buildCanvasAssistantPrompt(ctx context.Context, userPrompt string) string {
	p := s.Pack()
	var snap communityCatalogSnapshot
	if s.Site != nil {
		snap = s.communityCatalog(ctx, false)
	}
	exampleStyle := "FA-002"
	if def := defaultFreePackStyle(p, snap); strings.TrimSpace(def.Number) != "" {
		exampleStyle = def.Number
	}
	catalogBlock := buildCompactCatalogBlock(p, snap)

	var sb strings.Builder
	fmt.Fprintf(&sb, `根据用户需求「%s」生成手绘风节点画布 v2 工作流 JSON（严格只输出 JSON）：
{
  "title": "简短画布主题名（6-18字，不要写未命名画布）",
  "recommendedStyles": [
    {"id":"%s","reason":"简短中文推荐理由（10-22字）"}
  ],
  "nodes": [
    {"id":"params","type":"parameters","mode":"cartesian","x":36,"y":36,"fieldOrder":["prompt","style1","layout","ratio","mode"],"fields":{"prompt":["主题：这张图要讲述的故事、叙事内容或核心要点（不写镜头构图与留白）\n文案：呈现在这张图上的精炼文案"],"style1":["%s"],"layout":["<从图型目录按内容挑选的编号>"],"ratio":["3:4"],"mode":["graphic-text"]}},
    {"id":"output","type":"output","mode":"cartesian","repeat":1,"resolution":"1k","x":500,"y":36}
  ],
  "edges": [
    {"id":"e1","from":"params","to":"output"}
  ]
}
重要出图数量与配对规则（必须严格遵守，严禁产生多余重复图）：
1. fields.prompt 是「图片清单数组」：数组里每 1 条元素都会生成 1 张独立图片（例如 6 张图 = prompt 放 6 条）。
2. **主题与文案叙事规则（只讲叙事+配文案，严禁指挥画面、严禁拆碎单张主题）**：
   - 做小红书/图文套图时，**不要拆到单独的 fields.text 字段**，直接把「主题 + 文案」写在每条 fields.prompt 同一个框里（最终直接拼入生图提示词）：
     - 主题：写清楚这一张要讲述的**故事、叙事内容或核心要点**，**且必须完全自包含（生图模型每次只看当前这 1 条，没有任何上下文！）**：严禁使用裸代词或抽象概括（如「她/他/两人/他们/主角/对方/同上/终于回应/约定」），每条主题（40~90字）必须写齐**具体是谁（明确角色名+简短核心外貌穿搭）、具体时间地点、可被画出来的动作互动与神态、关键故事物件**。同时**不要描写镜头排版指令**（严禁写镜头、特写、画面留白放标题等；画面设计与排版完全交由生图模型结合所选画风和图型自行发挥，也绝不要迎合画风改写主题）。
     - 文案：给出要呈现在这张图上的精炼文案（主标题、金句或要点）。
   - **不用写这张图片是否是封面或位置标签**（不要写「封面：」「开头吸引画面：」「结尾总结卡：」等）。
   - 反面教材：「开头吸引画面：成都老巷清晨，热气腾腾的小面馆门口，老板挑面的手部特写，暖黄灯光，背景有手写招牌和竹椅，画面留白可放标题。」
   - 正确示范：「主题：清晨六点的成都老巷，小面馆刚升起第一缕热气，老板一筷挑起挂满红油的小面，整条街的烟火气从这一碗开始醒来。\n文案：来成都的第一口烟火气，藏在清晨六点的老巷小面里」
   - 严禁把同一张图的内容拆分成多条 prompt；同一张图的「主题 + 文案」必须保留在 1 条 prompt 中。
3. 单图优先：当用户说「做一张图 / 画1张 / 单张 / 一张海报」或只描述了一张完整画面、没有要求「多张 / 系列 / 套图 / 组图 / 多页图文 / 分段输出图片 / 多个版本 / 对比不同画风」时，fields.prompt 必须严格只有 1 条完整提示词，style1/layout/ratio/mode 也各只放 1 项，且 output.repeat = 1（总预计输出 = 1 张）。
4. 多图/系列/分段拆图场景（如小红书 4-6 张图）与**图型挑选铁律**：
   - **严禁偷懒一律填 SC-008！** 必须结合每页的内容形态从「可选图型目录」挑选最匹配的编号：干货/攻略类封面可选 SC-001 / SC-023 / SC-014 / SC-008 等，干货清单/总结页优先用 IG-007 / IG-003 / SC-010 / SC-020 / IG-032，步骤流程用 IG-008 / IG-004 / IG-009，对比评测用 IG-005 / SC-003，情绪叙事/金句用 SC-005 / SC-007 / SC-024 / SC-025。**【漫画/故事直接开篇铁律】：若为漫画、漫剧、条漫、绘本或连载故事，严禁在第 1 页生成封面主题图或大标题海报页，第 1 页必须直接进入故事第 1 幕真实剧情，优先选用 SB-006 / SC-025 / SB-003 / SB-007 / SC-005 / SB-002 / SC-007 / SC-024。**
   - 若只变化 prompt，保持 style1/ratio/mode 各只放 1 项（不要把相同的 style1 重复放 6 份！），此时 6 条 prompt × 1 项画风 = 6 张图。
   - 若同时为每张图分别指定了对应的 layout（推荐：封面+干货+总结各自配不同图型）或 text，必须把 parameters（或 combine/output）的 mode 设为 "zip"（按顺序一一配对），并确保多项数组长度完全一致（例如 6 条 prompt 配 6 条 layout + mode:"zip" = 6 张图，绝不能用 "cartesian" 导致 6×6=36 张！）。
   - 仅当用户明确要求「画风对比 / 比例横评 / 多维组合矩阵」时，才允许在多个维度放多项并使用 mode:"cartesian"。
   - output.repeat 必须设为 1！绝不要把用户要的总张数（例如 6 张）填到 repeat 里（否则会变成 6×6=36 张重复图）。
5. 节点精简：仅当用户提到小红书、发笔记、配图和文案一起出、写标题/正文/标签时，才添加 copy 节点与 post 节点；普通单图/纯出图只需 parameters + output（需要垫图/参考图时再加 reference）。
6. 画风推荐与选型（必须从下方「可选画风编号」中挑选真实编号）：
   - 根据用户的内容题材、平台调性与情绪氛围，挑选 3 个风格各具特色且最契合的画风放入顶层 "recommendedStyles"（每项含 id 与 10-22 字中文 reason，第 1 项为首选）。
   - 用户未指定画风时，优先挑选免费/已解锁/自建画风，绝不要默认挑标有「(需解锁)」的画风；若用户明确点名了某画风名称或编号，必须优先匹配该画风。
   - 将第 1 项首选画风填入参数节点的 fields.style1；仅当用户明确要求「对比不同画风 / 多画风横评」时，才将 2-3 个推荐画风同时填入 fields.style1。
   - 推荐画风只作用于 style1 与 recommendedStyles，严禁为了迎合所选画风而改写 fields.prompt 中的主题内容。
7. **一角一节点铁律（适用于所有工作流）**：只要需求中有多个常驻角色（如情侣、夫妻、母女、搭档等），**每个角色必须拥有自己独立的 reference 角色定妆节点**（全部并联直连到 output 及 copy，各自设 sourceMode:"generate"、portraitRatio:"16:9"、portraitView:"three_view" 或 "four_view"），**绝对不能**把多个角色混写进同一个定妆节点或同一张定妆照！

节点类型支持：
- parameters(多参数卡，fields 支持 prompt|text|style1|layout|ratio|colors|tones|moods|mode|refs|fileName；其中 fields.fileName 为可选数组，与 fields.prompt 一一对应指定每张图落盘文件名，不含扩展名；亦支持节点级 fileNamePrefix)
- reference(参考图节点，仅当用户提到参考图/角色一致性/换装/垫图时添加；若为角色定妆，严禁把 2 个及以上角色塞进同一个节点，必须一角一个独立 reference 节点并各自设 sourceMode:"generate"、portraitRatio:"16:9"、portraitView:"three_view" 或 "four_view")
- parameter(单项参数)
- combine(参数组合)
- output(批量出图，接收上游参数与参考图并执行批量生成；文件命名统一在「出图参数」的批量数据表 / fields.fileName 中管理)
- copy(社媒文案生成节点，platform 支持 xiaohongshu|wechat|douyin|moments；需要文案时将上游参数同时连向 output 和 copy)
- post(笔记汇聚节点，不调用模型；有 copy 节点时添加，把 output 与 copy 都连向 post，组成可预览、导出的图文笔记)`, userPrompt, exampleStyle, exampleStyle)

	if catalogBlock != "" {
		sb.WriteString("\n\n")
		sb.WriteString(catalogBlock)
	}
	return sb.String()
}
