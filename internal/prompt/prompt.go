// Package prompt assembles bilingual prompts exactly as the Skill's
// prompt_style.py / resolve_reference.py do. Golden cases produced by the
// Skill (tests/fixtures/prompt_golden.json) keep the three implementations
// in agreement.
package prompt

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/yang0/handraw-client/internal/resources"
)

// Rules are the data-driven parts of the Skill's prompt builder. Defaults
// mirror prompt_style.py; a resource pack's prompt_rules.json overrides them.
type Rules struct {
	ReferenceIsolationZh  string   `json:"reference_isolation_zh"`
	ReferenceIsolationEn  string   `json:"reference_isolation_en"`
	GraphicTextSuffix         string   `json:"graphic_text_suffix"`
	LogoDesignInstruction     string   `json:"logo_design_instruction"`
	ComicNarrationInstruction string   `json:"comic_narration_instruction"`
	ComicBubbleInstruction    string   `json:"comic_bubble_instruction"`
	RedrawZh                  string   `json:"redraw_instruction_zh"`
	RedrawEn              string   `json:"redraw_instruction_en"`
	NegativeWords         []string `json:"negative_trait_words"`
	NegativeRegex         string   `json:"negative_trait_regex"`
	KeepRawStyles         []string `json:"keep_raw_styles"`
	PlaceholderZh         string   `json:"theme_placeholder_zh"`
	PlaceholderEn         string   `json:"theme_placeholder_en"`
}

var (
	reExplicitNoTextZh = regexp.MustCompile(`(?:不要有|不要出现|不要带|不要写|不要加|不要配|不要放|不要任何|不要|别再|别出现|别带|别写|别加|别配|别放|不出现|不带|不写|不加|不配|不放|禁止出现|禁止|严禁出现|严禁|去掉所有|去掉|去除|不含|无|没有|免去)(?:任何)?(?:文字|文案|字样|字幕|标题文字|字)|纯图(?:模式|片|画)?`)
	reNoTextQualityZh  = regexp.MustCompile(`^(?:重叠|遮挡|错误|错乱|错别字|乱码|变形|模糊|太小|太大|过多|太多|多余|杂乱|截断|溢出|丑陋|丑|拥挤|突兀|生硬|违和|死板|呆板|割裂|覆盖|重影|扭曲|残缺|发虚|糊|偏小|偏大|太密|拥挤|堆砌)`)
	reNoTextCanvasPre  = regexp.MustCompile(`(?:画面中|画面里|画面上|画面|图片中|图片里|图片上|图片|图中|图里|图上|全图|整图|整张图|整幅图|纯图|背景中|背景里|背景上|背景|插画|要求|生成|输出|做成|改成|只要|需要)$`)
	reNoTextCanvasPost = regexp.MustCompile(`^的?(?:插画|图片|画面|图|画|海报|封面|壁纸|背景|纯图|版本)`)
	reNoTextProsePre   = regexp.MustCompile(`(?:屏幕上|手机上|电脑上|显示器上|石碑上|墓碑上|碑上|碑面|纸上|信上|信纸上|纸条上|纸背|白纸上|书上|页上|本子上|墙上|门上|牌上|木牌上|黑板上|白板上|桌上|掌心里|手里|信封里|书里|纸里|上面|里面|表面|他|她|它|我|你|谁|人家|别人|大家)$`)
	reNoTextWriteActor = regexp.MustCompile(`(?:他|她|它|我|你|谁|大家|孩子|学生|别让他|别让她|让他|让她)$`)
	reNoTextProsePost  = regexp.MustCompile(`^(?:记载|记录|线索|证据|内容|信息|痕迹|遗迹|资料|说明|标注|记录着|写着|印着|刻着|留着|留下)`)
	reExplicitNoTextEn = regexp.MustCompile(`(?i)\b(?:no\s+(?:text|words|letters|caption|captions|typography|writing)|without\s+(?:any\s+)?(?:text|words|letters|captions?)|text[\s-]?free|textless|pure[\s-]?image)\b`)
	reNoTextQualityEn  = regexp.MustCompile(`(?i)^\s*(?:overlap|overlapping|errors?|artifacts?|garbled|distortion|distorted|blur|blurry|overflow|clipping|truncation|clutter|mess)\b`)
)

func isInsideDialogueQuotes(s string, start, end int) bool {
	pairs := [][2]rune{{'“', '”'}, {'「', '」'}, {'『', '』'}}
	for _, pair := range pairs {
		depth := 0
		for _, r := range s[:start] {
			if r == pair[0] {
				depth++
			} else if r == pair[1] && depth > 0 {
				depth--
			}
		}
		if depth > 0 && strings.ContainsRune(s[end:], pair[1]) {
			return true
		}
	}
	return false
}

// HasExplicitNoTextIntent reports whether the user's text explicitly requests an
// image without text / pure-image mode, while ignoring negative quality rules
// such as "不要文字重叠" or "no text errors" (#753) and narrative prose such as
// "屏幕上没有字" or "石碑上没有文字" (#980).
func HasExplicitNoTextIntent(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" {
		return false
	}
	for _, loc := range reExplicitNoTextZh.FindAllStringIndex(s, -1) {
		if isInsideDialogueQuotes(s, loc[0], loc[1]) {
			continue
		}
		before := strings.TrimRight(s[:loc[0]], " \t\r\n")
		after := strings.TrimLeft(s[loc[1]:], " \t\r\n")
		if reNoTextQualityZh.MatchString(after) {
			continue
		}
		matched := s[loc[0]:loc[1]]
		if strings.HasPrefix(matched, "纯图") && strings.HasPrefix(after, "书") {
			continue
		}
		// Avoid false positives on compound words like "无关字", "无限文字", "无可字", "无字数限制", "不要字数".
		if strings.HasPrefix(matched, "无") && (strings.HasPrefix(after, "限制") || strings.HasPrefix(after, "数")) {
			continue
		}
		if strings.HasPrefix(after, "数") {
			continue
		}
		// Require "不要字/不加字/无字/没有字" followed by boundary/punctuation/common verbs rather than arbitrary compound nouns like "字典/字体/字号/字迹/字条".
		if strings.HasSuffix(matched, "字") && !strings.HasSuffix(matched, "文字") && !strings.HasSuffix(matched, "字样") && !strings.HasSuffix(matched, "字幕") {
			if after != "" {
				if strings.HasPrefix(after, "天书") || strings.HasPrefix(after, "碑") || strings.HasPrefix(after, "条") {
					continue
				}
				if strings.HasPrefix(after, "画") && !strings.HasPrefix(after, "画面") {
					continue
				}
				r := []rune(after)[0]
				if strings.ContainsRune("典体号间距色号数段形迹幕牌贴风节据", r) {
					continue
				}
			}
		}
		// "没有文字/没有字" in stories almost always describes a prop/surface ("屏幕上没有字", "石碑上没有文字").
		// Only treat "没有..." as a rendering instruction when anchored to an image/canvas context.
		if strings.HasPrefix(matched, "没有") {
			if !reNoTextCanvasPre.MatchString(before) && !reNoTextCanvasPost.MatchString(after) {
				continue
			}
		}
		// Guard "无/不含" against descriptive story prose ("石碑上无字", "无文字记载", "他手里无字").
		if strings.HasPrefix(matched, "无") || strings.HasPrefix(matched, "不含") {
			if reNoTextProsePost.MatchString(after) {
				continue
			}
			if !reNoTextCanvasPre.MatchString(before) && reNoTextProsePre.MatchString(before) {
				continue
			}
		}
		// Guard "不要写字/别写字/不写字" when preceded by a story character actor ("他不写字", "别让他写字").
		if strings.HasPrefix(matched, "不要写") || strings.HasPrefix(matched, "别写") || strings.HasPrefix(matched, "不写") {
			if reNoTextWriteActor.MatchString(before) {
				continue
			}
		}
		return true
	}
	for _, loc := range reExplicitNoTextEn.FindAllStringIndex(s, -1) {
		after := s[loc[1]:]
		if reNoTextQualityEn.MatchString(after) {
			continue
		}
		return true
	}
	return false
}

// IsLogoLayoutID reports whether a layout code belongs to the LG-* logo category.
func IsLogoLayoutID(id string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(id)), "LG-")
}

// IsLogoLayout reports whether a Layout is a logo design layout.
func IsLogoLayout(l resources.Layout) bool {
	return strings.EqualFold(strings.TrimSpace(l.Category), "logo") || IsLogoLayoutID(l.ID)
}

// IsComicStoryboardLayoutID reports whether a layout code belongs to the SB-* comic-storyboard category (#335).
func IsComicStoryboardLayoutID(id string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(id)), "SB-")
}

// IsComicStoryboardLayout reports whether a Layout is a comic storyboard layout (#335).
func IsComicStoryboardLayout(l resources.Layout) bool {
	cat := strings.ToLower(strings.TrimSpace(l.Category))
	return cat == "comic-storyboard" || cat == "comic" || cat == "storyboard" || IsComicStoryboardLayoutID(l.ID)
}

// ComicStoryboardTags returns the bracketed narration / speech-bubble directives
// enabled for a comic storyboard layout (#335, #367).
// When narration is disabled on a comic storyboard, explicitly suppresses explanatory
// prose narration boxes so comic panels stay clean for voiced motion-comic playback
// while preserving crisp dialogue bubbles, SFX onomatopoeia, and impact keywords.
func ComicStoryboardTags(r Rules, narration, bubble bool) string {
	var b strings.Builder
	if narration {
		if strings.TrimSpace(r.ComicNarrationInstruction) != "" {
			b.WriteString(r.ComicNarrationInstruction)
		}
		if bubble && strings.TrimSpace(r.ComicBubbleInstruction) != "" {
			b.WriteString(r.ComicBubbleInstruction)
		}
		return b.String()
	}
	if bubble {
		b.WriteString("【漫画分镜禁写讲解旁白：严禁在漫画分镜上方、底部或格内添加讲解说明文字或旁白；仅允许保留清晰简短的角色对白气泡、夸张漫画音效拟声词（如轰/铛/咔嚓/刷）或2~4字大号重点冲击词】")
		if strings.TrimSpace(r.ComicBubbleInstruction) != "" {
			b.WriteString(r.ComicBubbleInstruction)
		}
		return b.String()
	}
	b.WriteString("【纯视觉无字漫画分镜：画面内严禁任何旁白、讲解说明文字与对话气泡，仅通过人物神态、构图与动作画面叙事】")
	return b.String()
}

func DefaultRules() Rules {
	return Rules{
		ReferenceIsolationZh: "所附图片仅用于参考画风。只提取参考图的风格特征，例如线条、笔触、媒介、材质、色彩倾向和整体视觉语言；" +
			"不要使用、复制或延续参考图中的任何主体、人物、动物、服装、道具、动作、姿态、场景、背景、构图、布局、文字或故事。" +
			"最终画面内容完全以用户提供的主题为准。",
		ReferenceIsolationEn: "Use the attached image only as a style reference. Extract only its stylistic qualities, such as linework, brushwork, medium, " +
			"material texture, color tendencies, and overall visual language. Do not use, copy, or carry over any subject, person, animal, " +
			"clothing, prop, action, pose, setting, background, composition, layout, text, or story from the reference image. " +
			"The user's written theme is the sole source for the image content.",
		GraphicTextSuffix:         "【图文模式：画面必须包含清晰可读的文字。请按以下优先级决定“写什么字”与“画什么图”：\n1. 哲理金句/知识要点/明确文案（如观点句、格言、分条干货、引号或“文案：”标注）：必须忠实保留原话与核心要点，不擅自删改或稀释原意；字数较多时按图型拆分为主标题、副标题或编号要点排版，并用恰当的视觉隐喻或示意插画呼应。\n2. 简单概念/短词（如“圣诞快乐”“早安”“自律”）：以该词作为主标题，再根据所选图型的文字区域与风格，自主补充贴切精炼的副标题、祝福语或短句要点（留白型只配1句点睛，信息/多格型补齐各栏短文案），并围绕主题设计有记忆点的画面或隐喻（人物、动物、器物、场景皆可）。\n3. 纯画面描述（如“橘猫在雨夜窗边喝咖啡”）：按描述忠实绘图，禁止把画面描述直白印成文字，而应提炼画面情绪升华出高级短文案。\n4. 混合长输入：把观点、标语、金句与要点渲染为文字；把动作、构图、光影与风格词仅用于绘图，绝不把指令词印入画面。\n通用要求：文字语言与用户主题保持一致（无无关外文与乱码），字体笔触融入画风、层级清晰、无错别字、不遮挡主体。文字参与构图，图文一体】",
		LogoDesignInstruction:     "【高级logo设计，极具设计感】",
		ComicNarrationInstruction: "【漫画旁白框：在图片上方、底部或画格边缘用清晰易读的矩形旁白框呈现旁白陈述，中文字体清晰工整、无错别字、不遮挡人物面部】",
		ComicBubbleInstruction:    "【漫画对白气泡：角色台词与对话必须绘制在白色漫画对白气泡内，气泡尖尾清晰指向说话人，气泡文字清晰工整、中文无错别字、不遮挡人脸；音效拟声词紧贴发声动作】",
		RedrawZh:                  "【请只提取人物的五官特征和姿态，场景轮廓，在画风上严格按 选择的风格重新画，不要在原照片上加质感。】",
		RedrawEn:          "[Extract only the character's facial features and posture, and the scene contours. Strictly redraw from scratch according to the selected style; do not add texture or filters onto the original photo.]",
		NegativeWords:     []string{"避免", "不要", "不准", "禁止"},
		NegativeRegex:     `无(?:写实纹理|精细材质|真实纹理)`,
		KeepRawStyles:     []string{"FE-048", "FE-049", "FE-051", "FH-050", "FD-042", "240", "242", "257", "259", "260"},
		PlaceholderZh:     "【请在此输入画面主题，或在生图模型中垫入你的照片】",
		PlaceholderEn:     "[Enter theme here, or attach your photo in the image AI]",
	}
}

// RulesFrom merges a pack's prompt_rules.json over the defaults. It accepts
// the Skill's nested schema (schema_version 1) and the flat field names.
func RulesFrom(raw json.RawMessage) Rules {
	r := DefaultRules()
	if len(raw) == 0 {
		return r
	}
	var nested struct {
		RefIso       map[string]string `json:"reference_isolation"`
		Suffix       string            `json:"graphic_text_suffix"`
		Redraw       map[string]string `json:"redraw_instruction"`
		Placeholder  map[string]string `json:"theme_placeholder"`
		TraitsFilter struct {
			NegativeWords []string `json:"negative_words"`
			NegativeRegex string   `json:"negative_regex"`
			KeepRawStyles []string `json:"keep_raw_styles"`
			KeepRawLegacy []string `json:"keep_raw_legacy"`
		} `json:"traits_filter"`
	}
	if json.Unmarshal(raw, &nested) == nil && nested.RefIso != nil {
		over := Rules{
			ReferenceIsolationZh: nested.RefIso["zh"], ReferenceIsolationEn: nested.RefIso["en"],
			GraphicTextSuffix: nested.Suffix,
			RedrawZh:          nested.Redraw["zh"], RedrawEn: nested.Redraw["en"],
			PlaceholderZh: nested.Placeholder["zh"], PlaceholderEn: nested.Placeholder["en"],
			NegativeWords: nested.TraitsFilter.NegativeWords, NegativeRegex: nested.TraitsFilter.NegativeRegex,
			KeepRawStyles: append(append([]string{}, nested.TraitsFilter.KeepRawStyles...), nested.TraitsFilter.KeepRawLegacy...),
		}
		return merge(r, over)
	}
	var over Rules
	if json.Unmarshal(raw, &over) != nil {
		return r
	}
	return merge(r, over)
}

// isLegacyGraphicTextSuffix reports whether s is a deprecated graphic-text
// suffix carried over from older resource packs (e.g. a leftover
// prompt_rules.json from before the embedded builtin pack migration).
// Ignoring it prevents stale local packs from silently downgrading the
// structured DefaultRules().GraphicTextSuffix (#630).
func isLegacyGraphicTextSuffix(s string) bool {
	return strings.Contains(s, "如果主题直白包含画面元素那就按主题出图")
}

func isLegacyComicInstruction(s string) bool {
	trimmed := strings.TrimSpace(s)
	return trimmed == "【气泡文字清晰】" || trimmed == "【在图片上方或底部有清晰的旁白陈述】"
}

func merge(r, over Rules) Rules {
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&r.ReferenceIsolationZh, over.ReferenceIsolationZh)
	set(&r.ReferenceIsolationEn, over.ReferenceIsolationEn)
	if !isLegacyGraphicTextSuffix(over.GraphicTextSuffix) {
		set(&r.GraphicTextSuffix, over.GraphicTextSuffix)
	}
	set(&r.LogoDesignInstruction, over.LogoDesignInstruction)
	if !isLegacyComicInstruction(over.ComicNarrationInstruction) {
		set(&r.ComicNarrationInstruction, over.ComicNarrationInstruction)
	}
	if !isLegacyComicInstruction(over.ComicBubbleInstruction) {
		set(&r.ComicBubbleInstruction, over.ComicBubbleInstruction)
	}
	set(&r.RedrawZh, over.RedrawZh)
	set(&r.RedrawEn, over.RedrawEn)
	set(&r.NegativeRegex, over.NegativeRegex)
	set(&r.PlaceholderZh, over.PlaceholderZh)
	set(&r.PlaceholderEn, over.PlaceholderEn)
	if len(over.NegativeWords) > 0 {
		r.NegativeWords = over.NegativeWords
	}
	if len(over.KeepRawStyles) > 0 {
		r.KeepRawStyles = over.KeepRawStyles
	}
	return r
}

// Input is one prompt request. Fields mirror prompt_style.py's arguments.
type Input struct {
	OrderedComicText bool `json:"-"` // script lettering is the entire theme
	Style    string `json:"style"`
	Style2   string `json:"style2,omitempty"` // fusion: second style (client extension)
	Layout   string `json:"layout"`
	Color    string `json:"color"`
	Tone     string `json:"tone,omitempty"` // client extension
	Mood     string `json:"mood,omitempty"` // client extension
	Theme    string `json:"theme"`
	Ratio    string `json:"ratio"`
	Subject  string `json:"subject"`
	Text     string `json:"text"`
	Model    string `json:"model"`
	Mode                      string `json:"mode"` // pure-image | graphic-text
	Redraw                    bool   `json:"redraw"`
	ComicNarration            bool   `json:"comicNarration,omitempty"` // 漫画分镜旁白开关 (#335)
	ComicBubble               bool   `json:"comicBubble,omitempty"`    // 漫画分镜气泡文字开关 (#335)
	Language                  string `json:"language"`                 // auto | zh | en (only affects layout prompts)
	Extra                     string `json:"extra,omitempty"` // free-form additions (client extension)
	SuppressStyleRefIsolation bool   `json:"suppressStyleRefIsolation,omitempty"`
	SuppressGraphicTextSuffix bool   `json:"suppressGraphicTextSuffix,omitempty"` // omit poster copywriting suffix for visual reference sheets (#326)
}

// Result is the assembled prompt plus what the generator needs.
type Result struct {
	Zh             string   `json:"zh"`
	En             string   `json:"en"`
	Primary        string   `json:"primary"` // the one to send: layout prompts are single-language
	Language       string   `json:"language"`
	StyleID        string   `json:"styleId,omitempty"`
	LayoutID       string   `json:"layoutId,omitempty"`
	ColorID        string   `json:"colorId,omitempty"`
	ReferenceImage string   `json:"referenceImage,omitempty"` // pack-relative image to attach
	UseReference   bool     `json:"useReference"`
	Activation     string   `json:"activation,omitempty"`
	GraphicText    bool     `json:"graphicText"`
	Labels         []string `json:"labels"`
	Tags           string   `json:"tags"` // 【画风：FA-013 】【图型：IG-038 】
}

// Decision mirrors resolve_reference.resolve.
type Decision struct {
	NameActivation   string `json:"nameActivation"`
	TraitsActivation string `json:"traitsActivation"`
	Activation       string `json:"activation"`
	UseReference     bool   `json:"useReference"`
	Traits           string `json:"traits"`
	ReferencePath    string `json:"referencePath"`
	Note             string `json:"note"`
}

var cjk = regexp.MustCompile(`[\x{3400}-\x{9fff}]`)

func DetectLanguage(s string) string {
	if cjk.MatchString(s) {
		return "zh"
	}
	return "en"
}

var traitSplit = regexp.MustCompile(`[；;。\n]+`)

// PositiveTraits drops negative clauses ("避免…", "不要…").
func (r Rules) PositiveTraits(traits string) string {
	if traits == "" {
		return ""
	}
	neg := regexp.MustCompile(r.NegativeRegex)
	var kept []string
	for _, part := range traitSplit.Split(traits, -1) {
		part = strings.Trim(part, " ，,、：:。；;\t")
		if part == "" {
			continue
		}
		skip := false
		for _, w := range r.NegativeWords {
			if strings.Contains(part, w) {
				skip = true
				break
			}
		}
		if skip || (r.NegativeRegex != "" && neg.MatchString(part)) {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, "；")
}

// Resolve decides whether name, traits, or a reference image activates a style for a model.
func Resolve(p *resources.Pack, r Rules, model string, s resources.Style) Decision {
	if model == "" {
		model = "gpt-image-2"
	}
	entry := map[string]string{}
	for k, v := range p.Capabilities.Default {
		if sv, ok := v.(string); ok {
			entry[k] = sv
		}
	}
	if prof, ok := p.Capabilities.Models[model]; ok {
		if prof.NameActivation != "" {
			entry["name_activation"] = prof.NameActivation
		}
		if prof.TraitsActivation != "" {
			entry["traits_activation"] = prof.TraitsActivation
		}
		if prof.Note != "" {
			entry["note"] = prof.Note
		}
		legacy := ""
		for l, n := range p.Aliases {
			if n == s.Number {
				legacy = l
				break
			}
		}
		st, ok := prof.Styles[s.Number]
		if !ok && legacy != "" {
			st = prof.Styles[legacy]
		}
		for k, v := range st {
			entry[k] = v
		}
	}
	na := orDefault(entry["name_activation"], "unknown")
	ta := orDefault(entry["traits_activation"], "unknown")
	// Self-authored style notes can include exclusions in the very same
	// sentence as the reference. Do not drop that entire sentence.
	keepRaw := s.Source == "mine"
	for _, k := range r.KeepRawStyles {
		if k == s.Number {
			keepRaw = true
		}
	}
	for l, n := range p.Aliases {
		if n == s.Number {
			for _, k := range r.KeepRawStyles {
				if k == l {
					keepRaw = true
				}
			}
		}
	}
	traits := s.Traits
	if !keepRaw {
		traits = r.PositiveTraits(s.Traits)
	}
	if cleaned, stripped := SanitizeStyleTraitsForSubject(traits); stripped {
		traits = cleaned
	}
	d := Decision{NameActivation: na, TraitsActivation: ta, Note: entry["note"]}
	switch {
	case na == "strong":
		d.Activation, d.UseReference, d.Traits = "name+style", false, ""
	case ta == "strong" && traits != "":
		d.Activation, d.UseReference, d.Traits = "name+style+traits", false, traits
	default:
		d.UseReference, d.Traits = true, traits
		if traits != "" {
			d.Activation = "name+style+traits+reference-image"
		} else {
			d.Activation = "name+style+reference-image"
		}
	}
	if d.UseReference {
		if s.Grid != "" && !isRemoteImageRef(s.Grid) {
			d.ReferencePath = s.Grid
		} else if !isRemoteImageRef(s.Image) {
			d.ReferencePath = s.Image
		}
	}
	return d
}

func isRemoteImageRef(ref string) bool {
	r := strings.ToLower(strings.TrimSpace(ref))
	return strings.HasPrefix(r, "/files/remote") || strings.HasPrefix(r, "http://") || strings.HasPrefix(r, "https://")
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

type colorInfo struct {
	ID, NameZh, NameEn, PromptZh, PromptEn string
}

var colorSplit = regexp.MustCompile(`[,+、/]+`)

func resolveSingleColor(p *resources.Pack, q string) (colorInfo, error) {
	ql := strings.ToLower(strings.TrimSpace(q))
	isID := strings.HasPrefix(ql, "c-")
	qNum := ""
	if isID {
		qNum = strings.TrimLeft(strings.TrimPrefix(ql, "c-"), "0")
	}
	for _, c := range p.Colors {
		cid := strings.ToLower(c.ID)
		cNum := strings.TrimLeft(strings.TrimPrefix(cid, "c-"), "0")
		if ql == cid || (qNum != "" && qNum == cNum) || strings.Contains(strings.ToLower(c.NameZh), ql) || strings.Contains(strings.ToLower(c.NameEn), ql) {
			return colorInfo{c.ID, c.NameZh, c.NameEn, c.PromptZh, c.PromptEn}, nil
		}
	}
	if isID {
		return colorInfo{}, fmt.Errorf("未知主题色编号：%s", q)
	}
	name := strings.TrimSpace(q)
	return colorInfo{"", name, name, "主题色：" + name + "。", "Theme color: " + name + "."}, nil
}

func resolveColor(p *resources.Pack, q string) (colorInfo, error) {
	var tokens []string
	for _, t := range colorSplit.Split(q, -1) {
		if t = strings.TrimSpace(t); t != "" {
			tokens = append(tokens, t)
		}
	}
	if len(tokens) <= 1 {
		return resolveSingleColor(p, q)
	}
	var res []colorInfo
	for _, t := range tokens {
		c, err := resolveSingleColor(p, t)
		if err != nil {
			return colorInfo{}, err
		}
		res = append(res, c)
	}
	var ids, zhNames, enNames, zhPlain []string
	for _, c := range res {
		if c.ID != "" {
			ids = append(ids, c.ID)
		}
		if c.NameEn != "" {
			zhNames = append(zhNames, c.NameZh+"（"+c.NameEn+"）")
		} else {
			zhNames = append(zhNames, c.NameZh)
		}
		enNames = append(enNames, c.NameEn)
		zhPlain = append(zhPlain, c.NameZh)
	}
	out := colorInfo{ID: strings.Join(ids, " + "), NameZh: strings.Join(zhPlain, " 搭配 "), NameEn: strings.Join(enNames, " + ")}
	if len(res) == 2 {
		out.PromptZh = fmt.Sprintf("主题色：主色为%s（%s），点缀色为%s（%s）。", res[0].NameZh, res[0].NameEn, res[1].NameZh, res[1].NameEn)
		out.PromptEn = fmt.Sprintf("Theme color: %s as primary tone, accented with %s.", res[0].NameEn, res[1].NameEn)
	} else {
		out.PromptZh = "主题色：" + strings.Join(zhNames, " 搭配 ") + "。"
		out.PromptEn = "Theme color: " + strings.Join(enNames, " paired with ") + "."
	}
	return out, nil
}

// Build assembles the prompt. It follows prompt_style.py main() line by line,
// then appends client extensions (tone, mood, fusion, extra) which the Skill
// does not have; with those empty the output equals the Skill's.
func Build(p *resources.Pack, r Rules, in Input) (Result, error) {
	if in.OrderedComicText {
		in.Language = "zh"
	}
	explicitPureImage := strings.EqualFold(strings.TrimSpace(in.Mode), "pure-image")
	res := Result{Labels: []string{}}
	if in.Mode == "" {
		in.Mode = "pure-image"
	}
	// Poster shares the graphic-text engine; its composition instructions
	// arrive in Extra, while the saved recipe retains the poster selection.
	if in.Mode == "poster" {
		in.Mode = "graphic-text"
	}
	if in.Language == "" {
		in.Language = "auto"
	}
	if in.Model == "" {
		in.Model = "gpt-image-2"
	}
	if strings.TrimSpace(in.Theme) == "" {
		if in.Language == "en" {
			in.Theme = r.PlaceholderEn
		} else {
			in.Theme = r.PlaceholderZh
		}
	}
	if in.Style == "" && in.Layout == "" && in.Color == "" {
		return res, fmt.Errorf("请至少选择画风、图型或主题色之一")
	}
	var color *colorInfo
	if in.Color != "" {
		c, err := resolveColor(p, in.Color)
		if err != nil {
			return res, err
		}
		color = &c
		res.ColorID = c.ID
		res.Labels = append(res.Labels, "主题色 "+strings.TrimSpace(c.ID+" "+c.NameZh))
	}
	var style *resources.Style
	var authorZh, authorEn string
	if in.Style != "" {
		s, ok := p.Style(in.Style)
		if !ok {
			return res, fmt.Errorf("找不到画风 %s", in.Style)
		}
		style = &s
		if ref := s.PromptReference(); ref != "" {
			authorZh = "参考作者/风格名称：" + strings.TrimRight(ref, "。") + "。"
			authorEn = " Reference author/style name: " + strings.TrimRight(ref, ".") + "."
		}
		res.StyleID = s.Number
		res.Labels = append(res.Labels, "画风 "+s.Number+" "+s.GenerationName)
	}
	var zhExtra, enExtra []string
	if in.Ratio != "" {
		zhExtra = append(zhExtra, "画幅："+in.Ratio)
		enExtra = append(enExtra, "aspect ratio: "+in.Ratio)
	}
	if in.Subject != "" {
		zhExtra = append(zhExtra, "主体限制："+in.Subject)
		enExtra = append(enExtra, "subject constraints: "+in.Subject)
	}
	if in.Text != "" {
		zhExtra = append(zhExtra, "文字要求："+in.Text)
		enExtra = append(enExtra, "text requirement: "+in.Text)
	}
	extraZh := strings.Join(zhExtra, "；")
	extraEn := strings.Join(enExtra, "; ")
	extZh, extEn := extensions(p, in)

	if in.Layout != "" {
		l, ok := p.Layout(in.Layout)
		if !ok {
			return res, fmt.Errorf("找不到图型 %s", in.Layout)
		}
		res.LayoutID = l.ID
		res.Labels = append(res.Labels, "图型 "+l.ID+" "+l.Name)
		lang := in.Language
		if lang == "auto" {
			lang = DetectLanguage(in.Theme)
		}
		res.Language = lang
		isEcom := l.Category == "ecommerce" || strings.HasPrefix(l.ID, "EC-")
		isLogo := IsLogoLayout(l)
		isComic := IsComicStoryboardLayout(l)
		var parts []string
		layoutPrompt := l.PromptZh
		if lang != "zh" {
			layoutPrompt = l.PromptEn
		}
		if strings.TrimSpace(layoutPrompt) == "" {
			layoutPrompt = l.PromptZh
		}
		if strings.TrimSpace(layoutPrompt) == "" {
			layoutPrompt = l.Description
		}
		if lang == "zh" {
			parts = []string{"图型：" + l.Name + "。"}
			if !in.OrderedComicText {
				parts = append(parts, "主题："+in.Theme+"。")
			}
			parts = append(parts, "排版要求："+layoutPrompt)
		} else {
			name := l.NameEn
			if name == "" {
				name = l.Name
			}
			parts = []string{"Layout: " + name + ".", "Theme: " + in.Theme + ".", "Layout instructions: " + layoutPrompt}
		}
		if color != nil {
			cp := color.PromptZh
			if lang != "zh" {
				cp = color.PromptEn
			}
			parts = append(parts[:1], append([]string{cp}, parts[1:]...)...)
		}
		if style != nil {
			d := Resolve(p, r, in.Model, *style)
			biasGuard := StyleHasSubjectBias(style.GenerationName, style.Traits)
			if lang == "zh" {
				parts = append(parts, "风格名称："+style.GenerationName+"。"+authorZh)
				if d.Traits != "" {
					parts = append(parts, "核心风格特征："+strings.TrimRight(d.Traits, "。")+"。")
				}
				if biasGuard {
					parts = append(parts, "主体忠实约束：画风仅控制笔触、线条、配色与材质肌理，画面中的人物性别、身份、年龄、服饰与场景必须严格以「主题」及所附参考图为准，严禁擅自混入风格例图中与主题或参考图无关的人物、动物或场景。")
				}
			} else {
				parts = append(parts, "Style name: "+style.GenerationName+"."+authorEn)
				if d.Traits != "" {
					parts = append(parts, "Core style traits: "+d.Traits+".")
				}
				if biasGuard {
					parts = append(parts, "Subject fidelity: apply this style strictly to brushwork, linework, palette, and texture only; keep character gender, identity, attire, pose, and setting 100% faithful to the Theme and attached reference images without introducing unrelated people, animals, or rooms from style examples.")
				}
			}
			res.Activation = d.Activation
			// Graphic-text layouts never put the reference into the prompt, but the
			// generator may still attach it for weakly activated styles.
			res.UseReference = d.UseReference
			res.ReferenceImage = d.ReferencePath
		}
		if in.Redraw {
			if lang == "zh" {
				parts = append(parts, r.RedrawZh)
			} else {
				parts = append(parts, r.RedrawEn)
			}
		}
		if lang == "zh" {
			if extraZh != "" {
				if in.OrderedComicText {
					parts = append(parts, extraZh)
				} else {
					parts = append(parts, "；"+extraZh)
				}
			}
		} else if extraEn != "" {
			parts = append(parts, extraEn+".")
		}
		wantComicTags := !isLogo && !isEcom && (isComic || in.ComicNarration || in.ComicBubble)
		if wantComicTags {
			if cTags := ComicStoryboardTags(r, in.ComicNarration, in.ComicBubble); cTags != "" {
				parts = append(parts, cTags)
			}
		}
		if in.OrderedComicText {
			return orderedComicResult(res, strings.Join(parts, "")+extZh, in, r), nil
		}
		if isLogo {
			if strings.TrimSpace(r.LogoDesignInstruction) != "" {
				parts = append(parts, r.LogoDesignInstruction)
			}
			res.GraphicText = false
		} else if isComic && !in.ComicNarration {
			// When explanatory narration text is turned off for comic storyboards (#367),
			// omit the generic GraphicTextSuffix ("图片必须有文字，文案由你来升华") so image
			// models do not invent prose caption boxes inside comic panels. Social cards (SC-*)
			// are unaffected and continue to receive full graphic-text instructions.
			res.GraphicText = in.ComicBubble
		} else if !isEcom && !in.SuppressGraphicTextSuffix && !explicitPureImage {
			parts = append(parts, r.GraphicTextSuffix)
			res.GraphicText = true
		} else {
			res.GraphicText = false
		}
		if lang == "zh" {
			res.Zh = strings.Join(parts, "") + extZh
			res.Primary = res.Zh
		} else {
			res.En = strings.Join(parts, " ") + extEn
			res.Primary = res.En
		}
		res.Tags = tags(res)
		return res, nil
	}

	comicTags := ""
	if in.ComicNarration || in.ComicBubble {
		comicTags = ComicStoryboardTags(r, in.ComicNarration, in.ComicBubble)
	}
	suffix := ""
	if in.Mode == "graphic-text" && !in.SuppressGraphicTextSuffix {
		suffix = r.GraphicTextSuffix
		res.GraphicText = true
	}
	zhX, enX := "", ""
	if extraZh != "" {
		zhX = "；" + extraZh
	}
	if extraEn != "" {
		enX = " " + extraEn + "."
	}
	redZh, redEn := "", ""
	if in.Redraw {
		redZh, redEn = r.RedrawZh, " "+r.RedrawEn
	}
	if style == nil {
		if in.OrderedComicText {
			return orderedComicResult(res, color.PromptZh+zhX+comicTags+extZh, in, r), nil
		}
		res.Zh = fmt.Sprintf("%s主题：%s。%s%s%s%s", color.PromptZh, in.Theme, zhX, redZh, comicTags, suffix) + extZh
		res.En = fmt.Sprintf("%s Theme: %s.%s%s%s%s", color.PromptEn, in.Theme, enX, redEn, comicTags, suffix) + extEn
		res.Language = DetectLanguage(in.Theme)
		res.Primary = pick(res)
		res.Tags = tags(res)
		return res, nil
	}
	d := Resolve(p, r, in.Model, *style)
	res.Activation = d.Activation
	res.UseReference = d.UseReference
	res.ReferenceImage = d.ReferencePath
	traitsZh, traitsEn := "", ""
	if d.Traits != "" {
		traitsZh = "核心风格特征：" + strings.TrimRight(d.Traits, "。") + "。"
		traitsEn = " Core style traits: " + d.Traits + "."
	}
	if StyleHasSubjectBias(style.GenerationName, style.Traits) {
		traitsZh += "主体忠实约束：画风仅控制笔触、线条、配色与材质肌理，画面中的人物性别、身份、年龄、服饰与场景必须严格以「主题」及所附参考图为准，严禁擅自混入风格例图中与主题或参考图无关的人物、动物或场景。"
		traitsEn += " Subject fidelity: apply this style strictly to brushwork, linework, palette, and texture only; keep character gender, identity, attire, pose, and setting 100% faithful to the Theme and attached reference images without introducing unrelated people, animals, or rooms from style examples."
	}
	refZh, refEn := "", ""
	if d.UseReference && in.Mode == "pure-image" && !in.SuppressStyleRefIsolation {
		if d.ReferencePath != "" {
			refZh = "参考图：请上传本地参考图 " + d.ReferencePath + "。" + r.ReferenceIsolationZh
			refEn = " Reference image: upload local reference image " + d.ReferencePath + ". " + r.ReferenceIsolationEn
		} else {
			refZh = "参考图：" + r.ReferenceIsolationZh
			refEn = " Reference image: " + r.ReferenceIsolationEn
		}
	}
	colZh, colEn := "", ""
	if color != nil {
		colZh, colEn = color.PromptZh, " "+color.PromptEn
	}
	if in.OrderedComicText {
		prefix := "风格名称：" + style.GenerationName + "。" + colZh + authorZh
		return orderedComicResult(res, prefix+traitsZh+refZh+zhX+comicTags+extZh, in, r), nil
	}
	res.Zh = "风格名称：" + style.GenerationName + "。" + colZh + "主题：" + in.Theme + "。" + authorZh + traitsZh + refZh + zhX + redZh + comicTags + suffix + extZh
	res.En = "Style name: " + style.GenerationName + "." + colEn + " Theme: " + in.Theme + "." + authorEn + traitsEn + refEn + enX + redEn + comicTags + suffix + extEn
	res.Language = DetectLanguage(in.Theme)
	res.Primary = pick(res)
	res.Tags = tags(res)
	return res, nil
}

const ComicReadingOrder = "按顺序显示主题中的文字。"

// ComicTextBlock keeps the actual words separate from layout/style directions.
func ComicTextBlock(text string) string {
	return "主题：" + text + "\n\n" + ComicReadingOrder
}

func orderedComicResult(res Result, prefix string, in Input, r Rules) Result {
	res.Language = "zh"
	res.GraphicText = in.Mode == "graphic-text" && !in.SuppressGraphicTextSuffix
	res.Zh = strings.TrimSpace(prefix + "\n\n" + ComicTextBlock(in.Theme))
	if res.GraphicText && r.GraphicTextSuffix != "" {
		res.Zh += "\n\n" + r.GraphicTextSuffix
	}
	res.Primary, res.Tags = res.Zh, tags(res)
	return res
}

// ForGeneration rewrites a prompt for direct API use: the "please upload
// local reference image <path>" sentence becomes "the attached image",
// because the generator attaches the file itself.
func ForGeneration(res Result, r Rules) string {
	s := res.Primary
	if res.ReferenceImage != "" {
		s = strings.Replace(s, "参考图：请上传本地参考图 "+res.ReferenceImage+"。", "参考图：", 1)
		s = strings.Replace(s, " Reference image: upload local reference image "+res.ReferenceImage+".", " Reference image:", 1)
	}
	return s
}

func pick(res Result) string {
	if res.Language == "en" {
		return res.En
	}
	return res.Zh
}

func tags(res Result) string {
	var b strings.Builder
	if res.StyleID != "" {
		b.WriteString("【画风：" + res.StyleID + " 】")
	}
	if res.LayoutID != "" {
		b.WriteString("【图型：" + res.LayoutID + " 】")
	}
	return b.String()
}

// extensions renders client-only options (fusion, tone, mood, extra).
func extensions(p *resources.Pack, in Input) (zh, en string) {
	var z, e []string
	if in.Style2 != "" {
		if s, ok := p.Style(in.Style2); ok {
			zhName, enName := s.GenerationName, s.GenerationName
			if ref := s.PromptReference(); ref != "" {
				zhName += "（" + ref + "）"
				enName += " (" + ref + ")"
			}
			z = append(z, "融合第二画风："+zhName+"，两种画风的笔触与材质有机融合，不要拼贴。")
			e = append(e, "Fuse with a second style: "+enName+"; blend linework and materials organically, no collage.")
		}
	}
	if in.Tone != "" {
		if t, ok := p.Tone(in.Tone); ok {
			z = append(z, fmt.Sprintf("影调：%s，%s。", t.NameZh, t.DescZh))
			e = append(e, fmt.Sprintf("Tone: %s, %s.", t.NameEn, strings.ToLower(t.DescEn)))
		}
	}
	if in.Mood != "" {
		z = append(z, "情绪："+in.Mood+"。")
		e = append(e, "Mood: "+in.Mood+".")
	}
	if strings.TrimSpace(in.Extra) != "" {
		z = append(z, strings.TrimSpace(in.Extra))
		e = append(e, strings.TrimSpace(in.Extra))
	}
	if len(z) == 0 {
		return "", ""
	}
	return strings.Join(z, ""), " " + strings.Join(e, " ")
}
