package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/yang0/handraw-client/internal/providers"
)

const (
	maxCustomNodeFields  = 8
	maxCustomNodeOptions = 20
	maxCustomNodeRows    = 32
)

// CustomNodeField defines a single declarative control rendered inside a Canvas custom_node.
type CustomNodeField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Kind        string   `json:"kind"` // "text" | "textarea" | "select" | "toggle" | "number"
	Options     []string `json:"options,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Value       any      `json:"value"`
}

// CustomNodeSpec defines an AI-designed declarative Canvas node (#996).
type CustomNodeSpec struct {
	Title          string            `json:"title"`
	Icon           string            `json:"icon"`
	Description    string            `json:"description"`
	Runtime        string            `json:"runtime"`    // "ai_text" | "template"
	OutputKind     string            `json:"outputKind"` // "parameters" | "copy" | "report"
	Fields         []CustomNodeField `json:"fields"`
	PromptTemplate string            `json:"promptTemplate"`
}

// CustomNodeUpstream carries upstream Canvas node context into POST /api/canvas/custom-node/run.
type CustomNodeUpstream struct {
	Prompts    []string         `json:"prompts"`
	Texts      []string         `json:"texts"`
	Params     map[string]any   `json:"params"`
	ImageCount int              `json:"imageCount"`
	Rows       []map[string]any `json:"rows"`
}

// CustomNodeRow represents one structured generation row produced by a custom_node (outputKind="parameters").
type CustomNodeRow struct {
	Prompt   string `json:"prompt"`
	Ratio    string `json:"ratio,omitempty"`
	FileName string `json:"fileName,omitempty"`
	Note     string `json:"note,omitempty"`
}

type customNodeDesignRequest struct {
	Instruction string `json:"instruction"`
	Context     string `json:"context,omitempty"`
	Model       string `json:"model,omitempty"`
	ModelRef    string `json:"modelRef,omitempty"`
}

type customNodeRunRequest struct {
	Spec     CustomNodeSpec     `json:"spec"`
	Upstream CustomNodeUpstream `json:"upstream"`
	Model    string             `json:"model,omitempty"`
	ModelRef string             `json:"modelRef,omitempty"`
}

var (
	reCustomNodePlaceholder = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}`)
	reCustomNodeLinePrefix  = regexp.MustCompile(`^\s*(?:(?:\d{1,2})\s*(?:[.、)）]|[:：]\s+)|[-•·*▪▸]\s+)`)
	reCustomNodeRatioToken  = regexp.MustCompile(`\b(16:9|21:9|3:2|4:3|3:4|9:16|4:5|1:1|5:4|2:3)\b`)
)

func sanitizeCustomNodeFieldKey(raw string, idx int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fmt.Sprintf("field_%d", idx+1)
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
		case r == '-' || r == ' ':
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	for strings.Contains(out, "__") {
		out = strings.ReplaceAll(out, "__", "_")
	}
	if out == "" {
		return fmt.Sprintf("field_%d", idx+1)
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "f_" + out
	}
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

func normalizeCustomNodeFieldKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "text", "string", "input", "short_text":
		return "text"
	case "textarea", "multiline", "long_text", "paragraph":
		return "textarea"
	case "select", "enum", "radio", "chips", "choice", "dropdown":
		return "select"
	case "toggle", "boolean", "bool", "switch", "checkbox":
		return "toggle"
	case "number", "int", "integer", "float", "numeric", "slider":
		return "number"
	default:
		return "text"
	}
}

func coerceCustomNodeBool(v any) bool {
	switch val := v.(type) {
	case bool:
		return val
	case string:
		low := strings.ToLower(strings.TrimSpace(val))
		return low == "true" || low == "1" || low == "yes" || low == "on" || low == "是"
	case int:
		return val != 0
	case int64:
		return val != 0
	case float64:
		return val != 0
	default:
		return false
	}
}

func coerceCustomNodeNumber(v any) float64 {
	switch val := v.(type) {
	case float64:
		return val
	case int:
		return float64(val)
	case int64:
		return float64(val)
	case json.Number:
		if f, err := val.Float64(); err == nil {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err == nil {
			return f
		}
	}
	return 0
}

func formatCustomNodeValue(v any) string {
	if v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return val
	case bool:
		if val {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	case int:
		return strconv.Itoa(val)
	case int64:
		return strconv.FormatInt(val, 10)
	case json.Number:
		return val.String()
	default:
		b, err := json.Marshal(val)
		if err != nil {
			return fmt.Sprintf("%v", val)
		}
		return string(b)
	}
}

func sanitizeCustomNodeSpec(raw CustomNodeSpec, fallbackTitle string) CustomNodeSpec {
	out := CustomNodeSpec{
		Title:          strings.TrimSpace(raw.Title),
		Icon:           strings.TrimSpace(raw.Icon),
		Description:    strings.TrimSpace(raw.Description),
		Runtime:        strings.ToLower(strings.TrimSpace(raw.Runtime)),
		OutputKind:     strings.ToLower(strings.TrimSpace(raw.OutputKind)),
		Fields:         make([]CustomNodeField, 0, min(len(raw.Fields), maxCustomNodeFields)),
		PromptTemplate: strings.TrimSpace(raw.PromptTemplate),
	}

	if out.Title == "" {
		out.Title = firstStr(extractCleanTitle(fallbackTitle, 18), "AI 自定义节点")
	}
	if runes := []rune(out.Title); len(runes) > 24 {
		out.Title = strings.TrimSpace(string(runes[:24]))
	}
	if out.Icon == "" || len([]rune(out.Icon)) > 4 {
		out.Icon = "✨"
	}
	if out.Description == "" {
		out.Description = "按节点参数与上游输入自动处理并产出结构化结果"
	}
	if runes := []rune(out.Description); len(runes) > 120 {
		out.Description = strings.TrimSpace(string(runes[:120]))
	}

	switch out.Runtime {
	case "ai_text", "template":
	case "tpl", "static", "string":
		out.Runtime = "template"
	default:
		out.Runtime = "ai_text"
	}

	switch out.OutputKind {
	case "parameters", "copy", "report":
	case "params", "rows", "prompts":
		out.OutputKind = "parameters"
	case "text", "caption":
		out.OutputKind = "copy"
	default:
		out.OutputKind = "report"
	}

	usedKeys := make(map[string]bool, maxCustomNodeFields)
	for i, f := range raw.Fields {
		if len(out.Fields) >= maxCustomNodeFields {
			break
		}
		key := sanitizeCustomNodeFieldKey(f.Key, i)
		if usedKeys[key] {
			for seq := 2; usedKeys[key]; seq++ {
				key = fmt.Sprintf("%s_%d", sanitizeCustomNodeFieldKey(f.Key, i), seq)
			}
		}
		usedKeys[key] = true

		label := strings.TrimSpace(f.Label)
		if label == "" {
			label = key
		}
		if runes := []rune(label); len(runes) > 20 {
			label = strings.TrimSpace(string(runes[:20]))
		}

		kind := normalizeCustomNodeFieldKind(f.Kind)
		placeholder := strings.TrimSpace(f.Placeholder)
		if runes := []rune(placeholder); len(runes) > 80 {
			placeholder = strings.TrimSpace(string(runes[:80]))
		}

		var options []string
		if kind == "select" {
			seenOpt := map[string]bool{}
			for _, opt := range f.Options {
				o := strings.TrimSpace(opt)
				if o == "" || seenOpt[o] {
					continue
				}
				seenOpt[o] = true
				options = append(options, o)
				if len(options) >= maxCustomNodeOptions {
					break
				}
			}
			if len(options) == 0 {
				kind = "text"
			}
		}

		var val any
		switch kind {
		case "toggle":
			val = coerceCustomNodeBool(f.Value)
		case "number":
			val = coerceCustomNodeNumber(f.Value)
		case "select":
			sv := strings.TrimSpace(formatCustomNodeValue(f.Value))
			matched := false
			for _, opt := range options {
				if opt == sv {
					matched = true
					break
				}
			}
			if matched {
				val = sv
			} else {
				val = options[0]
			}
		default:
			val = strings.TrimSpace(formatCustomNodeValue(f.Value))
		}

		out.Fields = append(out.Fields, CustomNodeField{
			Key:         key,
			Label:       label,
			Kind:        kind,
			Options:     options,
			Placeholder: placeholder,
			Value:       val,
		})
	}

	if out.PromptTemplate == "" {
		if out.Runtime == "template" {
			var parts []string
			for _, f := range out.Fields {
				parts = append(parts, fmt.Sprintf("{{%s}}", f.Key))
			}
			parts = append(parts, "{{input}}")
			out.PromptTemplate = strings.Join(parts, "\n")
		} else {
			out.PromptTemplate = fmt.Sprintf("请根据上游输入与节点参数，完成「%s」处理任务：\n上游内容：\n{{input}}", out.Title)
		}
	}

	return out
}

func buildFallbackCustomNodeSpec(instruction string) CustomNodeSpec {
	inst := strings.TrimSpace(instruction)
	low := strings.ToLower(inst)
	cleanTitle := extractCleanTitle(inst, 16)
	if cleanTitle == "" {
		cleanTitle = "AI 自定义节点"
	}

	isTemplate := strings.Contains(inst, "模板") || strings.Contains(inst, "拼接") ||
		strings.Contains(inst, "前缀") || strings.Contains(inst, "后缀") ||
		strings.Contains(inst, "替换") || strings.Contains(inst, "格式化") ||
		strings.Contains(inst, "零成本") || strings.Contains(low, "template")

	isParams := strings.Contains(inst, "拆解") || strings.Contains(inst, "拆分") ||
		strings.Contains(inst, "分镜") || strings.Contains(inst, "构图") ||
		strings.Contains(inst, "五端") || strings.Contains(inst, "规格") ||
		strings.Contains(inst, "参数") || strings.Contains(inst, "提示词") ||
		strings.Contains(inst, "多比例") || strings.Contains(inst, "变体") ||
		strings.Contains(low, "prompt") || strings.Contains(low, "parameter")

	isCopy := strings.Contains(inst, "标题") || strings.Contains(inst, "文案") ||
		strings.Contains(inst, "标签") || strings.Contains(inst, "小红书") ||
		strings.Contains(inst, "种草") || strings.Contains(inst, "脚本") ||
		strings.Contains(inst, "口播") || strings.Contains(inst, "话术") ||
		strings.Contains(low, "copy") || strings.Contains(low, "caption")

	isReport := strings.Contains(inst, "质检") || strings.Contains(inst, "审核") ||
		strings.Contains(inst, "检查") || strings.Contains(inst, "评分") ||
		strings.Contains(inst, "打分") || strings.Contains(inst, "评审") ||
		strings.Contains(inst, "诊断") || strings.Contains(inst, "风险") ||
		strings.Contains(inst, "对比") || strings.Contains(inst, "报告") ||
		strings.Contains(low, "review") || strings.Contains(low, "audit")

	if isTemplate {
		outKind := "copy"
		if isParams {
			outKind = "parameters"
		}
		return sanitizeCustomNodeSpec(CustomNodeSpec{
			Title:       cleanTitle,
			Icon:        "🧩",
			Description: "零 AI 成本模板节点：按自定义前后缀与变量拼接格式化上游内容",
			Runtime:     "template",
			OutputKind:  outKind,
			Fields: []CustomNodeField{
				{Key: "prefix", Label: "前缀文本", Kind: "text", Placeholder: "例如：高清摄影风格，", Value: ""},
				{Key: "suffix", Label: "后缀文本", Kind: "text", Placeholder: "例如：，自然柔和光影，无文字水印", Value: ""},
				{Key: "note", Label: "附加说明", Kind: "text", Placeholder: "可选补充标签或规格", Value: ""},
			},
			PromptTemplate: "{{prefix}}{{input}}{{suffix}}",
		}, inst)
	}

	if isParams {
		return sanitizeCustomNodeSpec(CustomNodeSpec{
			Title:       cleanTitle,
			Icon:        "🎛️",
			Description: "将上游主题拆解为多组可直接生图的参数行（支持同步到下游参数节点）",
			Runtime:     "ai_text",
			OutputKind:  "parameters",
			Fields: []CustomNodeField{
				{Key: "count", Label: "拆解条数", Kind: "number", Value: 5},
				{Key: "ratio", Label: "默认画幅", Kind: "select", Options: []string{"自动适配", "16:9", "3:4", "9:16", "1:1"}, Value: "自动适配"},
				{Key: "focus", Label: "拆解侧重点", Kind: "textarea", Placeholder: "例如：按五端设备比例区分构图留白，或按场景递进拆分", Value: firstNRunes(inst, 60)},
			},
			PromptTemplate: "请根据以下上游主题与要求，拆解为 {{count}} 条可直接用于生图的独立画面提示词（画幅策略：{{ratio}}；拆解要求：{{focus}}）。\n上游输入：\n{{input}}",
		}, inst)
	}

	if isReport {
		return sanitizeCustomNodeSpec(CustomNodeSpec{
			Title:       cleanTitle,
			Icon:        "🔎",
			Description: "按预设维度审核上游内容，输出清晰的问题清单与可执行修改建议",
			Runtime:     "ai_text",
			OutputKind:  "report",
			Fields: []CustomNodeField{
				{Key: "strictness", Label: "审核尺度", Kind: "select", Options: []string{"标准", "严格", "宽松"}, Value: "标准"},
				{Key: "includeFix", Label: "附带改写建议", Kind: "toggle", Value: true},
				{Key: "criteria", Label: "重点检查项", Kind: "textarea", Placeholder: "例如：卖点是否清晰、是否存在违禁词、视觉信息是否过载", Value: firstNRunes(inst, 60)},
			},
			PromptTemplate: "请以「{{strictness}}」尺度对以下上游内容进行专业审核与打分（重点检查：{{criteria}}；是否附带改写建议：{{includeFix}}），分条列出亮点、问题与可执行优化动作。\n待检内容：\n{{input}}",
		}, inst)
	}

	if isCopy {
		return sanitizeCustomNodeSpec(CustomNodeSpec{
			Title:       cleanTitle,
			Icon:        "✍️",
			Description: "基于上游主题与画面信息，生成高转化标题、正文文案与话题标签",
			Runtime:     "ai_text",
			OutputKind:  "copy",
			Fields: []CustomNodeField{
				{Key: "platform", Label: "目标平台", Kind: "select", Options: []string{"小红书", "公众号", "抖音", "朋友圈"}, Value: "小红书"},
				{Key: "tone", Label: "表达口吻", Kind: "select", Options: []string{"干货种草", "情绪共鸣", "专业简洁", "幽默犀利"}, Value: "干货种草"},
				{Key: "titleCount", Label: "备选标题数", Kind: "number", Value: 5},
				{Key: "extra", Label: "额外要求", Kind: "textarea", Placeholder: "如关键词、互动提问或避雷词", Value: firstNRunes(inst, 60)},
			},
			PromptTemplate: "请面向「{{platform}}」平台，以「{{tone}}」口吻产出 {{titleCount}} 个吸睛标题、一段精炼正文与 5~8 个高相关话题标签。额外要求：{{extra}}\n上游素材：\n{{input}}",
		}, inst)
	}

	return sanitizeCustomNodeSpec(CustomNodeSpec{
		Title:       cleanTitle,
		Icon:        "✨",
		Description: "根据上游输入与自定义参数执行智能分析与加工",
		Runtime:     "ai_text",
		OutputKind:  "report",
		Fields: []CustomNodeField{
			{Key: "goal", Label: "处理目标", Kind: "textarea", Placeholder: "描述你希望节点完成的具体加工逻辑", Value: firstNRunes(inst, 80)},
			{Key: "detailLevel", Label: "输出详略", Kind: "select", Options: []string{"精炼要点", "详细展开"}, Value: "精炼要点"},
		},
		PromptTemplate: "请按「{{detailLevel}}」风格完成以下任务：{{goal}}\n上游输入：\n{{input}}",
	}, inst)
}

func customNodeSpecToMap(spec CustomNodeSpec) map[string]any {
	fields := make([]any, 0, len(spec.Fields))
	for _, f := range spec.Fields {
		fm := map[string]any{
			"key":   f.Key,
			"label": f.Label,
			"kind":  f.Kind,
			"value": f.Value,
		}
		if len(f.Options) > 0 {
			fm["options"] = f.Options
		}
		if f.Placeholder != "" {
			fm["placeholder"] = f.Placeholder
		}
		fields = append(fields, fm)
	}
	return map[string]any{
		"title":          spec.Title,
		"icon":           spec.Icon,
		"description":    spec.Description,
		"runtime":        spec.Runtime,
		"outputKind":     spec.OutputKind,
		"fields":         fields,
		"promptTemplate": spec.PromptTemplate,
	}
}

func customNodeSpecFromMap(nm map[string]any) CustomNodeSpec {
	var spec CustomNodeSpec
	if nm == nil {
		return sanitizeCustomNodeSpec(spec, "")
	}
	// If nested under "spec", read that first and overlay top-level keys.
	if nested, ok := nm["spec"].(map[string]any); ok && nested != nil {
		if b, err := json.Marshal(nested); err == nil {
			_ = json.Unmarshal(b, &spec)
		}
	}
	if b, err := json.Marshal(nm); err == nil {
		var top CustomNodeSpec
		if json.Unmarshal(b, &top) == nil {
			if strings.TrimSpace(top.Title) != "" {
				spec.Title = top.Title
			}
			if strings.TrimSpace(top.Icon) != "" {
				spec.Icon = top.Icon
			}
			if strings.TrimSpace(top.Description) != "" {
				spec.Description = top.Description
			}
			if strings.TrimSpace(top.Runtime) != "" {
				spec.Runtime = top.Runtime
			}
			if strings.TrimSpace(top.OutputKind) != "" {
				spec.OutputKind = top.OutputKind
			}
			if len(top.Fields) > 0 {
				spec.Fields = top.Fields
			}
			if strings.TrimSpace(top.PromptTemplate) != "" {
				spec.PromptTemplate = top.PromptTemplate
			}
		}
	}
	return sanitizeCustomNodeSpec(spec, spec.Title)
}

// POST /api/canvas/custom-node/design (#996)
func (s *Server) canvasCustomNodeDesign(w http.ResponseWriter, r *http.Request) (any, error) {
	var req customNodeDesignRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	inst := strings.TrimSpace(req.Instruction)
	if inst == "" {
		return nil, bad("请描述你想设计的自定义节点功能")
	}
	modelRef := strings.TrimSpace(firstStr(req.Model, req.ModelRef))
	ctxNote := strings.TrimSpace(req.Context)

	sysPrompt := `你是节点画布的「AI 自定义节点设计师」。根据用户的一句话需求，设计一个结构清晰、立即可用的声明式自定义节点 JSON 规格（CustomNodeSpec）。
严格只输出一个合法 JSON 对象（不要输出 Markdown 代码块或任何解释）：
{
  "title": "简短节点名（4~14字，如「五端构图拆解器」「电商卖点质检官」）",
  "icon": "1个贴切的 Emoji",
  "description": "一句话说明节点作用与产出（15~45字）",
  "runtime": "ai_text 或 template（纯字符拼接/前后缀/固定格式用 template，需要理解/拆解/写作/评审用 ai_text）",
  "outputKind": "parameters | copy | report（产出多组生图提示词/比例/文件名用 parameters；产出标题文案标签用 copy；产出检查报告/评分/分析用 report）",
  "fields": [
    {
      "key": "英文小写下划线标识如 count",
      "label": "中文控件标签（2~8字）",
      "kind": "text | textarea | select | toggle | number",
      "options": ["仅 kind=select 时填写 2~6 个选项"],
      "placeholder": "简短输入提示",
      "value": "合理的默认值（select 必须在 options 中，toggle 用布尔，number 用数字）"
    }
  ],
  "promptTemplate": "节点执行模板，用 {{fieldKey}} 引用上方字段，用 {{input}} 引用上游节点传入的主题或文案"
}
硬性约束：
1. fields 数量控制在 2~5 个（严禁超过 8 个），每个字段都要真实有用且在 promptTemplate 中用 {{key}} 引用。
2. select 选项控制在 2~6 个以内，方便渲染为按钮芯片。
3. 当用户需要拆解多张图提示词/分镜/多设备构图参数时，outputKind 必须为 "parameters"。`

	userMsg := "请设计一个自定义节点，需求如下：\n" + inst
	if ctxNote != "" {
		userMsg += "\n\n当前画布上下文：\n" + firstNRunes(ctxNote, 600)
	}

	aiCtx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	chatRes, err := s.executeHostChatWithJSONFallback(aiCtx, hostChatRequest{
		ModelRef:   modelRef,
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg}},
		JSONMode:   true,
	})
	if err != nil {
		fb := buildFallbackCustomNodeSpec(inst)
		return map[string]any{
			"ok":             true,
			"spec":           fb,
			"fallback":       true,
			"fallbackReason": firstNRunes(strings.TrimSpace(err.Error()), 200),
		}, nil
	}

	rawText := strings.TrimSpace(asString(chatRes["text"]))
	cand := extractJSON(rawText)
	if cand == "" {
		cand = stripJSONCandidate(rawText)
	}
	if cand == "" {
		fb := buildFallbackCustomNodeSpec(inst)
		return map[string]any{
			"ok":             true,
			"spec":           fb,
			"fallback":       true,
			"fallbackReason": "AI 未返回有效 JSON 规格",
		}, nil
	}

	// Support either direct CustomNodeSpec JSON or wrapped {"spec": {...}}.
	var wrapper struct {
		Spec *CustomNodeSpec `json:"spec"`
	}
	var parsed CustomNodeSpec
	if json.Unmarshal([]byte(cand), &wrapper) == nil && wrapper.Spec != nil &&
		(strings.TrimSpace(wrapper.Spec.Title) != "" || strings.TrimSpace(wrapper.Spec.PromptTemplate) != "") {
		parsed = *wrapper.Spec
	} else if err := json.Unmarshal([]byte(cand), &parsed); err != nil {
		fb := buildFallbackCustomNodeSpec(inst)
		return map[string]any{
			"ok":             true,
			"spec":           fb,
			"fallback":       true,
			"fallbackReason": "AI 返回的节点规格 JSON 解析失败",
		}, nil
	}

	if strings.TrimSpace(parsed.Title) == "" && strings.TrimSpace(parsed.PromptTemplate) == "" && len(parsed.Fields) == 0 {
		fb := buildFallbackCustomNodeSpec(inst)
		return map[string]any{
			"ok":             true,
			"spec":           fb,
			"fallback":       true,
			"fallbackReason": "AI 返回的节点规格为空",
		}, nil
	}

	clean := sanitizeCustomNodeSpec(parsed, inst)
	resp := map[string]any{
		"ok":   true,
		"spec": clean,
	}
	if m := strings.TrimSpace(asString(chatRes["model"])); m != "" {
		resp["model"] = m
	}
	return resp, nil
}

func buildCustomNodeUpstreamInput(up CustomNodeUpstream) string {
	var parts []string
	seen := map[string]bool{}
	add := func(s string) {
		t := strings.TrimSpace(s)
		if t == "" || seen[t] {
			return
		}
		seen[t] = true
		parts = append(parts, t)
	}
	for _, p := range up.Prompts {
		add(p)
	}
	for _, t := range up.Texts {
		add(t)
	}
	if len(parts) == 0 {
		for _, row := range up.Rows {
			if p := strings.TrimSpace(firstStr(asString(row["prompt"]), asString(row["text"]))); p != "" {
				add(p)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func renderCustomNodeTemplate(spec CustomNodeSpec, up CustomNodeUpstream) string {
	vals := make(map[string]string, len(spec.Fields)+len(up.Params)+2)
	for k, v := range up.Params {
		vals[strings.TrimSpace(k)] = formatCustomNodeValue(v)
	}
	vals["imageCount"] = strconv.Itoa(up.ImageCount)
	vals["input"] = buildCustomNodeUpstreamInput(up)
	for _, f := range spec.Fields {
		vals[f.Key] = formatCustomNodeValue(f.Value)
	}

	rendered := reCustomNodePlaceholder.ReplaceAllStringFunc(spec.PromptTemplate, func(match string) string {
		sub := reCustomNodePlaceholder.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		if rep, ok := vals[sub[1]]; ok {
			return rep
		}
		return match
	})
	return strings.TrimSpace(rendered)
}

func sanitizeCustomNodeRows(raw []CustomNodeRow) []CustomNodeRow {
	out := make([]CustomNodeRow, 0, min(len(raw), maxCustomNodeRows))
	for _, r := range raw {
		p := strings.TrimSpace(r.Prompt)
		if p == "" {
			continue
		}
		out = append(out, CustomNodeRow{
			Prompt:   p,
			Ratio:    strings.TrimSpace(r.Ratio),
			FileName: strings.TrimSpace(r.FileName),
			Note:     strings.TrimSpace(r.Note),
		})
		if len(out) >= maxCustomNodeRows {
			break
		}
	}
	return out
}

func parseCustomNodeRowsFromText(text string) []CustomNodeRow {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return []CustomNodeRow{}
	}

	// 1. Try JSON object {"text": "...", "rows": [...]} or JSON array first.
	if cand := extractJSON(trimmed); cand != "" {
		if _, rows, ok := parseCustomNodeParametersJSON(cand); ok && len(rows) > 0 {
			return rows
		}
	}

	// 2. Fallback: split by line, stripping bullet/number prefixes and optional "ratio | fileName | prompt" columns.
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	rows := make([]CustomNodeRow, 0, min(len(lines), maxCustomNodeRows))
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "```") || strings.HasPrefix(s, "#") {
			continue
		}
		s = strings.TrimSpace(reCustomNodeLinePrefix.ReplaceAllString(s, ""))
		if s == "" {
			continue
		}
		var row CustomNodeRow
		if strings.Contains(s, "|") {
			cols := strings.Split(s, "|")
			var cleanCols []string
			for _, c := range cols {
				if ct := strings.TrimSpace(c); ct != "" {
					cleanCols = append(cleanCols, ct)
				}
			}
			if len(cleanCols) >= 2 && reCustomNodeRatioToken.MatchString(cleanCols[0]) {
				row.Ratio = reCustomNodeRatioToken.FindString(cleanCols[0])
				if len(cleanCols) >= 3 && isLikelyFileNameToken(cleanCols[1]) {
					row.FileName = cleanCols[1]
					row.Prompt = strings.Join(cleanCols[2:], " | ")
				} else {
					row.Prompt = strings.Join(cleanCols[1:], " | ")
				}
			} else {
				row.Prompt = s
			}
		} else {
			row.Prompt = s
		}
		if row.Prompt != "" {
			rows = append(rows, row)
			if len(rows) >= maxCustomNodeRows {
				break
			}
		}
	}
	return rows
}

func isLikelyFileNameToken(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" || len([]rune(t)) > 48 || strings.ContainsAny(t, " \t\n，。！？") {
		return false
	}
	for _, r := range t {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

func parseCustomNodeParametersJSON(cand string) (string, []CustomNodeRow, bool) {
	// Object form: {"text": "...", "rows": [...]}.
	var obj struct {
		Text    string          `json:"text"`
		Summary string          `json:"summary"`
		Rows    []CustomNodeRow `json:"rows"`
		Items   []CustomNodeRow `json:"items"`
		Prompts []string        `json:"prompts"`
	}
	if err := json.Unmarshal([]byte(cand), &obj); err == nil {
		text := strings.TrimSpace(firstStr(obj.Text, obj.Summary))
		rows := sanitizeCustomNodeRows(obj.Rows)
		if len(rows) == 0 && len(obj.Items) > 0 {
			rows = sanitizeCustomNodeRows(obj.Items)
		}
		if len(rows) == 0 && len(obj.Prompts) > 0 {
			for _, p := range obj.Prompts {
				if pt := strings.TrimSpace(p); pt != "" {
					rows = append(rows, CustomNodeRow{Prompt: pt})
				}
			}
			rows = sanitizeCustomNodeRows(rows)
		}
		if len(rows) > 0 || text != "" {
			return text, rows, true
		}
	}

	// Array of CustomNodeRow objects.
	var arrRows []CustomNodeRow
	if err := json.Unmarshal([]byte(cand), &arrRows); err == nil {
		rows := sanitizeCustomNodeRows(arrRows)
		if len(rows) > 0 {
			return "", rows, true
		}
	}

	// Array of plain strings.
	var arrStr []string
	if err := json.Unmarshal([]byte(cand), &arrStr); err == nil {
		var rows []CustomNodeRow
		for _, s := range arrStr {
			if st := strings.TrimSpace(s); st != "" {
				rows = append(rows, CustomNodeRow{Prompt: st})
			}
		}
		rows = sanitizeCustomNodeRows(rows)
		if len(rows) > 0 {
			return "", rows, true
		}
	}

	return "", nil, false
}

func summarizeCustomNodeRowsText(rows []CustomNodeRow) string {
	if len(rows) == 0 {
		return ""
	}
	lines := make([]string, 0, len(rows))
	for i, r := range rows {
		meta := ""
		if r.Ratio != "" {
			meta += "[" + r.Ratio + "] "
		}
		if r.FileName != "" {
			meta += r.FileName + " · "
		}
		lines = append(lines, fmt.Sprintf("%d. %s%s", i+1, meta, r.Prompt))
	}
	return strings.Join(lines, "\n")
}

// POST /api/canvas/custom-node/run (#996)
func (s *Server) canvasCustomNodeRun(w http.ResponseWriter, r *http.Request) (any, error) {
	var req customNodeRunRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	spec := sanitizeCustomNodeSpec(req.Spec, req.Spec.Title)
	rendered := renderCustomNodeTemplate(spec, req.Upstream)

	if spec.Runtime == "template" {
		rows := []CustomNodeRow{}
		if spec.OutputKind == "parameters" {
			rows = parseCustomNodeRowsFromText(rendered)
		}
		return map[string]any{
			"ok":      true,
			"text":    rendered,
			"rows":    rows,
			"runtime": "template",
		}, nil
	}

	// ai_text runtime
	var userBuilder strings.Builder
	userBuilder.WriteString("【节点指令】\n")
	userBuilder.WriteString(rendered)
	if len(spec.Fields) > 0 {
		userBuilder.WriteString("\n\n【节点参数】\n")
		for _, f := range spec.Fields {
			userBuilder.WriteString(fmt.Sprintf("- %s (%s): %s\n", f.Label, f.Key, formatCustomNodeValue(f.Value)))
		}
	}
	upInput := buildCustomNodeUpstreamInput(req.Upstream)
	if upInput != "" && !strings.Contains(rendered, upInput) {
		userBuilder.WriteString("\n【上游文本/提示词】\n")
		userBuilder.WriteString(firstNRunes(upInput, 3000))
	}
	if req.Upstream.ImageCount > 0 {
		userBuilder.WriteString(fmt.Sprintf("\n\n【上游成图数量】%d 张", req.Upstream.ImageCount))
	}
	if len(req.Upstream.Params) > 0 {
		if pb, err := json.Marshal(req.Upstream.Params); err == nil {
			userBuilder.WriteString("\n【上游参数】")
			userBuilder.WriteString(firstNRunes(string(pb), 800))
		}
	}
	if len(req.Upstream.Rows) > 0 {
		if rb, err := json.Marshal(req.Upstream.Rows); err == nil {
			userBuilder.WriteString("\n【上游结构化行】")
			userBuilder.WriteString(firstNRunes(string(rb), 1500))
		}
	}

	var sysPrompt string
	jsonMode := false
	switch spec.OutputKind {
	case "parameters":
		jsonMode = true
		sysPrompt = fmt.Sprintf(`你是节点画布中的自定义执行节点「%s」（%s）。
请严格输出一个合法 JSON 对象（不要包含 Markdown 代码块之外的多余解释）：
{
  "text": "一句话总结本次拆解/加工结果",
  "rows": [
    {
      "prompt": "完整自包含、可直接生图的画面提示词",
      "ratio": "可选画幅比例，如 16:9 / 3:2 / 4:3 / 3:4 / 9:16 / 4:5 / 1:1",
      "fileName": "可选导出文件名（不含扩展名，如 01_PC_Desktop_16x9）",
      "note": "可选单条备注"
    }
  ]
}
要求：每条 row.prompt 必须完整、具体、可直接生图。`, spec.Title, spec.Description)
	case "copy":
		sysPrompt = fmt.Sprintf("你是节点画布中的自定义文案节点「%s」（%s）。请直接输出可直接发布或复用的高质量中文文案，结构清晰、无废话开场白。", spec.Title, spec.Description)
	default:
		sysPrompt = fmt.Sprintf("你是节点画布中的自定义分析/质检节点「%s」（%s）。请输出条理清晰、可执行的中文分析清单或建议报告。", spec.Title, spec.Description)
	}

	modelRef := strings.TrimSpace(firstStr(req.Model, req.ModelRef))
	aiCtx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	chatRes, err := s.executeHostChatWithJSONFallback(aiCtx, hostChatRequest{
		ModelRef:   modelRef,
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userBuilder.String()}},
		JSONMode:   jsonMode,
	})
	if err != nil {
		// Graceful local fallback so offline/unconfigured runs never hard-fail.
		fbText := rendered
		fbRows := []CustomNodeRow{}
		if spec.OutputKind == "parameters" {
			fbRows = parseCustomNodeRowsFromText(rendered)
			if len(fbRows) == 0 && upInput != "" {
				fbRows = parseCustomNodeRowsFromText(upInput)
			}
		}
		return map[string]any{
			"ok":             true,
			"text":           fbText,
			"rows":           fbRows,
			"runtime":        "ai_text",
			"fallback":       true,
			"fallbackReason": firstNRunes(strings.TrimSpace(err.Error()), 200),
		}, nil
	}

	rawText := strings.TrimSpace(asString(chatRes["text"]))
	if spec.OutputKind == "parameters" {
		text := ""
		var rows []CustomNodeRow
		if cand := extractJSON(rawText); cand != "" {
			if t, rs, ok := parseCustomNodeParametersJSON(cand); ok {
				text = t
				rows = rs
			}
		}
		if len(rows) == 0 {
			// Fallback to line-split prompts if plain text was returned.
			rows = parseCustomNodeRowsFromText(rawText)
			if text == "" {
				text = rawText
			}
		}
		if rows == nil {
			rows = []CustomNodeRow{}
		}
		if text == "" {
			text = summarizeCustomNodeRowsText(rows)
		}
		return map[string]any{
			"ok":      true,
			"text":    text,
			"rows":    rows,
			"runtime": "ai_text",
		}, nil
	}

	return map[string]any{
		"ok":      true,
		"text":    rawText,
		"rows":    []CustomNodeRow{},
		"runtime": "ai_text",
	}, nil
}
