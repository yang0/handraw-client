package server

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	personaDocKind  = "persona"
	xhsBatchDocKind = "xhs_batch"

	GateCanary    = "canary"
	GatePlanFirst = "plan_first"
	GatePlanEach  = "plan_each"
	GateAuto      = "auto"

	StyleStrategySingle         = "single"
	StyleStrategyPoolRoundRobin = "pool_round_robin"
	StyleStrategyPoolAI         = "pool_ai"
	StyleStrategyAIAuto         = "ai_auto"

	OnErrorPause = "pause"
	OnErrorSkip  = "skip"

	IPRefModeAuto         = "auto"
	IPRefModeCoverSummary = "cover_summary"
	IPRefModeAll          = "all"
	IPRefModeNone         = "none"
)

type PersonaProfile struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Niche             string            `json:"niche"`
	Audience          string            `json:"audience"`
	Tone              string            `json:"tone"`
	Pillars           string            `json:"pillars"`
	Taboos            string            `json:"taboos"`
	IPDescription     string            `json:"ipDescription,omitempty"`
	RefSpecs          []generateItemRef `json:"refSpecs,omitempty"`
	IPRefMode         string            `json:"ipRefMode,omitempty"` // auto | cover_summary | all | none
	DefaultStyle      string            `json:"defaultStyle,omitempty"`
	DefaultLayout     string            `json:"defaultLayout,omitempty"`
	DefaultRatio      string            `json:"defaultRatio,omitempty"`
	DefaultImageCount int               `json:"defaultImageCount,omitempty"`
	StylePool         []string          `json:"stylePool,omitempty"`
	Builtin           bool              `json:"builtin,omitempty"`
}

type BatchSlidePlan struct {
	Index      int    `json:"index"`
	Role       string `json:"role,omitempty"` // cover | body | summary
	Title      string `json:"title,omitempty"`
	Theme      string `json:"theme"`
	Text       string `json:"text,omitempty"`       // legacy only; unified into Theme (#307)
	Layout     string `json:"layout,omitempty"`
	UseRef     *bool  `json:"useRef,omitempty"`
	RefReason  string `json:"refReason,omitempty"`
	ImageID    string `json:"imageId,omitempty"`    // pinned generated image ID (#307)
	ImageRunID string `json:"imageRunId,omitempty"` // run ID owning ImageID (#307)
}

// isCoverSlide reports whether a storyboard slide is a Xiaohongshu cover (#307).
func isCoverSlide(sl BatchSlidePlan, idx int) bool {
	role := strings.ToLower(strings.TrimSpace(sl.Role))
	if role != "" {
		return role == "cover"
	}
	return idx == 0
}

// slideUnifiedTheme returns the single unified content theme for a slide.
// For legacy batches saved before #307 that separated Theme and Text, it
// preserves both without losing copy.
func slideUnifiedTheme(sl BatchSlidePlan) string {
	theme := strings.TrimSpace(sl.Theme)
	text := strings.TrimSpace(sl.Text)
	if theme == "" {
		return text
	}
	if text == "" || strings.Contains(theme, text) {
		return theme
	}
	return theme + "\n" + text
}

// effectiveSlideTheme produces the Theme field passed to prompt.Build /
// executeGenerate so cover slides explicitly identify themselves as 小红书封面图 (#307).
func effectiveSlideTheme(sl BatchSlidePlan, idx int) string {
	base := slideUnifiedTheme(sl)
	if base == "" {
		return ""
	}
	if isCoverSlide(sl, idx) && !strings.Contains(base, "小红书封面") {
		return "小红书封面图：" + base
	}
	return base
}

type BatchCopyResult struct {
	Platform    string   `json:"platform"`
	Titles      []string `json:"titles"`
	ActiveTitle string   `json:"activeTitle"`
	Content     string   `json:"content"`
	Tags        []string `json:"tags"`
	Model       string   `json:"model,omitempty"`
}

type BatchTopicItem struct {
	ID            string           `json:"id"`
	Index         int              `json:"index"`
	Topic         string           `json:"topic"`
	Angle         string           `json:"angle,omitempty"`
	ImageCount    int              `json:"imageCount"`
	StyleOverride string           `json:"styleOverride,omitempty"`
	ResolvedStyle string           `json:"resolvedStyle,omitempty"`
	StyleReason   string           `json:"styleReason,omitempty"`
	Enabled       bool             `json:"enabled"`
	Status        string           `json:"status"` // pending | planning | plan_ready | generating | copywriting | assembling | done | partial | failed | copy_failed | skipped
	PlanApproved  bool             `json:"planApproved,omitempty"`
	PlanSlides    []BatchSlidePlan `json:"planSlides,omitempty"`
	RunID         string           `json:"runId,omitempty"`
	CopyResult    *BatchCopyResult `json:"copyResult,omitempty"`
	PostID        string           `json:"postId,omitempty"`
	Error         string           `json:"error,omitempty"`
	Attempts      int              `json:"attempts,omitempty"`
}

type BatchVisualConfig struct {
	ModelRef   string            `json:"modelRef"`
	Resolution string            `json:"resolution"`
	Quality    string            `json:"quality,omitempty"`
	Style1     string            `json:"style1,omitempty"`
	Style2     string            `json:"style2,omitempty"`
	Layout     string            `json:"layout,omitempty"`
	Ratio      string            `json:"ratio,omitempty"`
	Color      string            `json:"color,omitempty"`
	Tone       string            `json:"tone,omitempty"`
	Mood       string            `json:"mood,omitempty"`
	Mode       string            `json:"mode,omitempty"`
	Whitespace string            `json:"whitespace,omitempty"`
	IPRefMode  string            `json:"ipRefMode,omitempty"` // auto | cover_summary | all | none
	Refs       []string          `json:"refs,omitempty"`
	RefSpecs   []generateItemRef `json:"refSpecs,omitempty"`
}

type BatchCopyConfig struct {
	Platform    string   `json:"platform"`
	Tone        string   `json:"tone"`
	Requirement string   `json:"requirement,omitempty"`
	ModelRef    string   `json:"modelRef,omitempty"`
	SkillIDs    []string `json:"skillIds,omitempty"`
}

type XHSBatchDoc struct {
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	CanvasID       string            `json:"canvasId,omitempty"`
	NodeID         string            `json:"nodeId,omitempty"`
	Persona        PersonaProfile    `json:"persona"`
	GateMode       string            `json:"gateMode"`      // canary | plan_first | auto
	StyleStrategy  string            `json:"styleStrategy"` // single | pool_round_robin | pool_ai | ai_auto
	StylePool      []string          `json:"stylePool,omitempty"`
	OnError        string            `json:"onError"` // pause | skip
	Status         string            `json:"status"`  // idle | running | paused | paused_canary | paused_plan_review | paused_error | paused_recovered | completed | canceled
	PauseReason    string            `json:"pauseReason,omitempty"`
	CanaryApproved bool              `json:"canaryApproved,omitempty"`
	PlanApproved   bool              `json:"planApproved,omitempty"`
	CurrentIndex   int               `json:"currentIndex"`
	VisualConfig   BatchVisualConfig `json:"visualConfig"`
	CopyConfig     BatchCopyConfig   `json:"copyConfig"`
	Items          []BatchTopicItem  `json:"items"`
	TopicFilePath  string            `json:"topicFilePath,omitempty"`
	CreatedAt      string            `json:"createdAt,omitempty"`
	UpdatedAt      string            `json:"updatedAt,omitempty"`
}

type TopicsTextMeta struct {
	Persona       string `json:"persona,omitempty"`
	DefaultCount  int    `json:"defaultCount,omitempty"`
	StyleStrategy string `json:"styleStrategy,omitempty"`
}

func NormalizeGateMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case GatePlanFirst, "plan", "review_plan":
		return GatePlanFirst
	case GatePlanEach, "each", "plan_per_topic":
		return GatePlanEach
	case GateAuto, "full_auto":
		return GateAuto
	default:
		return GateCanary
	}
}

func NormalizeStyleStrategy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case StyleStrategyPoolRoundRobin, "pool_rr", "round_robin":
		return StyleStrategyPoolRoundRobin
	case StyleStrategyPoolAI, "pool":
		return StyleStrategyPoolAI
	case StyleStrategyAIAuto, "ai", "auto":
		return StyleStrategyAIAuto
	default:
		return StyleStrategySingle
	}
}

func NormalizeOnError(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), OnErrorSkip) {
		return OnErrorSkip
	}
	return OnErrorPause
}

func NormalizeIPRefMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case IPRefModeCoverSummary, "cover", "cover_only":
		return IPRefModeCoverSummary
	case IPRefModeAll, "always":
		return IPRefModeAll
	case IPRefModeNone, "off", "disabled":
		return IPRefModeNone
	default:
		return IPRefModeAuto
	}
}

func boolPtr(v bool) *bool { return &v }

func cleanPersonaRefSpecs(specs []generateItemRef, fallbackNote string) []generateItemRef {
	if len(specs) == 0 {
		return nil
	}
	noteFallback := strings.TrimSpace(fallbackNote)
	seen := map[string]bool{}
	var out []generateItemRef
	for _, sp := range specs {
		p := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath))
		if p == "" {
			continue
		}
		key := strings.ToLower(p)
		if seen[key] {
			continue
		}
		seen[key] = true
		sp.Path = p
		sp.LocalPath = ""
		sp.Role = firstStr(strings.TrimSpace(sp.Role), "角色长相")
		sp.Note = firstStr(strings.TrimSpace(sp.Note), noteFallback)
		sp.Label = strings.TrimSpace(sp.Label)
		out = append(out, sp)
		if len(out) >= 6 {
			break
		}
	}
	return out
}

func isGlobalStyleOnlyRef(sp generateItemRef) bool {
	role := strings.TrimSpace(sp.Role)
	return role == "画风" || role == "配色"
}

// splitBatchRefs separates IP/character-gated refs from optional global style/color refs.
func splitBatchRefs(b *XHSBatchDoc) (ipSpecs []generateItemRef, globalSpecs []generateItemRef) {
	if b == nil {
		return nil, nil
	}
	seen := map[string]bool{}
	add := func(sp generateItemRef, forceIP bool) {
		p := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath))
		if p == "" {
			return
		}
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		seen[key] = true
		sp.Path = p
		sp.LocalPath = ""
		if forceIP {
			sp.Role = firstStr(strings.TrimSpace(sp.Role), "角色长相")
			sp.Note = firstStr(strings.TrimSpace(sp.Note), strings.TrimSpace(b.Persona.IPDescription))
			ipSpecs = append(ipSpecs, sp)
			return
		}
		if isGlobalStyleOnlyRef(sp) {
			globalSpecs = append(globalSpecs, sp)
		} else {
			sp.Role = firstStr(strings.TrimSpace(sp.Role), "角色长相")
			sp.Note = firstStr(strings.TrimSpace(sp.Note), strings.TrimSpace(b.Persona.IPDescription))
			ipSpecs = append(ipSpecs, sp)
		}
	}
	for _, sp := range b.Persona.RefSpecs {
		add(sp, true)
	}
	for _, sp := range b.VisualConfig.RefSpecs {
		add(sp, false)
	}
	for _, r := range b.VisualConfig.Refs {
		add(generateItemRef{Path: r, Role: "角色长相"}, false)
	}
	return ipSpecs, globalSpecs
}

func applyIPRefModeToSlides(slides []BatchSlidePlan, mode string, hasIPRefs bool) []BatchSlidePlan {
	mode = NormalizeIPRefMode(mode)
	total := len(slides)
	for i := range slides {
		if !hasIPRefs || mode == IPRefModeNone {
			slides[i].UseRef = boolPtr(false)
			if hasIPRefs && mode == IPRefModeNone && strings.TrimSpace(slides[i].RefReason) == "" {
				slides[i].RefReason = "本批关闭 IP 参考图"
			}
			continue
		}
		isCoverOrSummary := i == 0 || slides[i].Role == "cover" || slides[i].Role == "summary" || (total >= 3 && i == total-1)
		switch mode {
		case IPRefModeAll:
			slides[i].UseRef = boolPtr(true)
			if strings.TrimSpace(slides[i].RefReason) == "" {
				slides[i].RefReason = "整批每页带 IP 形象"
			}
		case IPRefModeCoverSummary:
			slides[i].UseRef = boolPtr(isCoverOrSummary)
			if strings.TrimSpace(slides[i].RefReason) == "" {
				if isCoverOrSummary {
					slides[i].RefReason = "封面/结尾 IP 出镜"
				} else {
					slides[i].RefReason = "干货页纯画面呈现"
				}
			}
		default: // auto
			if slides[i].UseRef == nil {
				slides[i].UseRef = boolPtr(isCoverOrSummary)
			}
			if strings.TrimSpace(slides[i].RefReason) == "" {
				if *slides[i].UseRef {
					slides[i].RefReason = "适合 IP 形象出镜"
				} else {
					slides[i].RefReason = "纯内容画面更清爽"
				}
			}
		}
	}
	return slides
}

func slideShouldUseIPRef(b *XHSBatchDoc, sl BatchSlidePlan, idx, total int, hasIPRefs bool) bool {
	if !hasIPRefs {
		return false
	}
	mode := NormalizeIPRefMode(firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode))
	if mode == IPRefModeNone {
		return false
	}
	if sl.UseRef != nil {
		return *sl.UseRef
	}
	if mode == IPRefModeAll {
		return true
	}
	return idx == 0 || sl.Role == "cover" || sl.Role == "summary" || (total >= 3 && idx == total-1)
}

func batchRefsSignature(b *XHSBatchDoc) string {
	if b == nil {
		return ""
	}
	ipSpecs, globalSpecs := splitBatchRefs(b)
	var parts []string
	for _, sp := range ipSpecs {
		parts = append(parts, "ip:"+strings.ToLower(strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)))+"|"+strings.TrimSpace(sp.Role)+"|"+strings.TrimSpace(sp.Note))
	}
	for _, sp := range globalSpecs {
		parts = append(parts, "gl:"+strings.ToLower(strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)))+"|"+strings.TrimSpace(sp.Role)+"|"+strings.TrimSpace(sp.Note))
	}
	parts = append(parts, "desc:"+strings.TrimSpace(b.Persona.IPDescription))
	parts = append(parts, "mode:"+NormalizeIPRefMode(firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode)))
	return strings.Join(parts, ";")
}

func stripRefDirectiveBlock(raw string) string {
	const marker = "【参考图使用说明（必须严格遵循所附参考图，优先级高于默认泛化想象）】"
	idx := strings.Index(raw, marker)
	if idx < 0 {
		return strings.TrimSpace(raw)
	}
	return strings.TrimSpace(raw[:idx])
}

func clampBatchImageCount(n, fallback int) int {
	if n <= 0 {
		n = fallback
	}
	if n <= 0 {
		n = 6
	}
	if n < 1 {
		return 1
	}
	if n > 12 {
		return 12
	}
	return n
}

func cleanStylePool(pool []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range pool {
		c := strings.TrimSpace(s)
		if c == "" {
			continue
		}
		key := strings.ToUpper(c)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out
}

func normalizeBatchDoc(b *XHSBatchDoc) {
	b.GateMode = NormalizeGateMode(b.GateMode)
	b.StyleStrategy = NormalizeStyleStrategy(b.StyleStrategy)
	b.OnError = NormalizeOnError(b.OnError)
	b.StylePool = cleanStylePool(b.StylePool)
	b.Persona.IPDescription = strings.TrimSpace(b.Persona.IPDescription)
	b.Persona.IPRefMode = NormalizeIPRefMode(b.Persona.IPRefMode)
	b.Persona.RefSpecs = cleanPersonaRefSpecs(b.Persona.RefSpecs, b.Persona.IPDescription)
	b.VisualConfig.IPRefMode = NormalizeIPRefMode(firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode))
	if strings.TrimSpace(b.Status) == "" {
		b.Status = "idle"
	}
	if strings.TrimSpace(b.VisualConfig.Ratio) == "" {
		b.VisualConfig.Ratio = firstStr(b.Persona.DefaultRatio, "3:4")
	}
	if strings.TrimSpace(b.VisualConfig.Resolution) == "" {
		b.VisualConfig.Resolution = "1k"
	}
	if strings.TrimSpace(b.VisualConfig.Mode) == "" {
		b.VisualConfig.Mode = "graphic-text"
	}
	b.CopyConfig.Platform = normalizeCanvasCopyPlatform(b.CopyConfig.Platform)
	if strings.TrimSpace(b.CopyConfig.Tone) == "" {
		b.CopyConfig.Tone = firstStr(b.Persona.Tone, "干货种草")
	}
	defCount := clampBatchImageCount(b.Persona.DefaultImageCount, 6)
	b.Persona.DefaultImageCount = defCount
	for i := range b.Items {
		it := &b.Items[i]
		if strings.TrimSpace(it.ID) == "" {
			it.ID = "tp_" + newShortID()
		}
		it.Index = i
		it.Topic = strings.TrimSpace(it.Topic)
		it.Angle = strings.TrimSpace(it.Angle)
		it.StyleOverride = strings.TrimSpace(it.StyleOverride)
		it.ResolvedStyle = strings.TrimSpace(it.ResolvedStyle)
		it.ImageCount = clampBatchImageCount(it.ImageCount, defCount)
		if strings.TrimSpace(it.Status) == "" {
			if it.Enabled {
				it.Status = "pending"
			} else {
				it.Status = "skipped"
			}
		}
	}
}

func builtinPersonaPresets() []PersonaProfile {
	return []PersonaProfile{
		{
			ID:                "preset_pet",
			Name:              "宠物博主 · 养宠干货与萌宠日常",
			Niche:             "宠物博主（猫狗科学喂养、新手避坑、行为解读与高萌日常）",
			Audience:          "18-35 岁新手铲屎官、多宠家庭、注重毛孩子健康与性价比的年轻宠物主",
			Tone:              "真实体验",
			Pillars:           "新手养宠避坑指南、宠物食品/用品实测对比、毛孩子行为冷知识、季节护理清单",
			Taboos:            "不做夸大医疗承诺，禁用生硬广告腔和「家人们谁懂啊」式陈词滥调",
			DefaultRatio:      "3:4",
			DefaultImageCount: 6,
			Builtin:           true,
		},
		{
			ID:                "preset_fashion",
			Name:              "穿搭博主 · 显瘦通勤与胶囊衣橱",
			Niche:             "穿搭博主（普通身材修饰、一衣多穿、季节通勤胶囊衣橱）",
			Audience:          "22-35 岁职场女性、梨形/小个子身材、追求高质感与省心搭配的通勤族",
			Tone:              "干货种草",
			Pillars:           "身材扬长避短公式、平价高质感单品对比、早八 5 分钟出门搭配、季节叠穿法则",
			Taboos:            "不制造身材焦虑，不空喊大牌，强调版型/颜色/比例等可复刻细节",
			DefaultRatio:      "3:4",
			DefaultImageCount: 6,
			Builtin:           true,
		},
		{
			ID:                "preset_food",
			Name:              "美食探店博主 · 懒人食谱与城市寻味",
			Niche:             "美食博主（15 分钟快手菜、低卡减脂餐、宝藏小店真实测评）",
			Audience:          "独居上班族、做饭新手、周末喜欢找地道美食的年轻人",
			Tone:              "温暖治愈",
			Pillars:           "零失败懒人食谱、一人食省钱备菜、城市小众好店避雷、食材选购技巧",
			Taboos:            "避免虚假滤镜夸赞，写出具体口感、配料比例和真实踩坑提醒",
			DefaultRatio:      "3:4",
			DefaultImageCount: 6,
			Builtin:           true,
		},
		{
			ID:                "preset_home",
			Name:              "家居收纳博主 · 租房改造与极简整理",
			Niche:             "家居生活博主（小户型收纳、租房氛围感改造、低成本居家好物）",
			Audience:          "租房青年、刚搬新家的小家庭、喜欢干净治愈居住空间的整理控",
			Tone:              "温暖治愈",
			Pillars:           "小空间扩容收纳术、百元租房改造清单、厨房/衣柜动线整理、提升幸福感小物件",
			Taboos:            "避免不切实际的昂贵软装堆砌，强调可抄作业的尺寸与整理步骤",
			DefaultRatio:      "3:4",
			DefaultImageCount: 6,
			Builtin:           true,
		},
		{
			ID:                "preset_tech",
			Name:              "效率工具 / AI 博主 · 实战提效工作流",
			Niche:             "效率与 AI 工具博主（AI 实战工作流、笔记知识库、打工人省时工具）",
			Audience:          "内容创作者、产品/运营/程序员、想用工具节省重复劳动的职场人",
			Tone:              "痛点反常识",
			Pillars:           "保姆级工作流拆解、免费替代神器合集、真实避坑对比、一人公司效率系统",
			Taboos:            "拒绝空泛概念词（赋能/一站式/颠覆），每页必须给出明确步骤或对比结论",
			DefaultRatio:      "3:4",
			DefaultImageCount: 6,
			Builtin:           true,
		},
		{
			ID:                "preset_growth",
			Name:              "自我成长博主 · 清醒复盘与副业精进",
			Niche:             "个人成长与职场博主（习惯养成、认知拆解、读书笔记、下班后精进）",
			Audience:          "20-35 岁渴望突破瓶颈、注重长期复利的职场新人与自由职业者",
			Tone:              "痛点反常识",
			Pillars:           "反内耗思维模型、读书精华一图看懂、高效复盘模板、可落地的微小行动清单",
			Taboos:            "拒绝空洞鸡汤和说教感，用具体生活场景和可执行方法替代大道理",
			DefaultRatio:      "3:4",
			DefaultImageCount: 6,
			Builtin:           true,
		},
	}
}

var (
	reInlineCountSuffix = regexp.MustCompile(`(?i)[\s,，;；:：]*[（(]?\s*(\d{1,2})\s*(?:张图?|图|页|p|slides?)\s*[）)]?\s*$`)
	rePureNumber        = regexp.MustCompile(`^\s*(\d{1,2})\s*(?:张图?|图|页|p)?\s*$`)
	reStyleCodeToken    = regexp.MustCompile(`(?i)^[a-z]{1,4}-[a-z0-9_-]{1,24}$`)
)

// ParseTopicsText parses a line-based topic list file into structured BatchTopicItem entries.
// Supported line formats:
//   - "选题内容 | 6"
//   - "选题内容 | 6 | FA-002"
//   - "选题内容\t6\tFA-002"
//   - "选题内容 (6图)" / "选题内容，6张"
//   - "选题内容" (uses header default_count or fallback defaultCount)
func ParseTopicsText(raw string, defaultCount int) ([]BatchTopicItem, TopicsTextMeta) {
	cleaned := strings.TrimPrefix(raw, "\uFEFF")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	lines := strings.Split(cleaned, "\n")

	meta := TopicsTextMeta{}
	effDefault := clampBatchImageCount(defaultCount, 6)

	var items []BatchTopicItem
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			comment := strings.TrimSpace(strings.TrimLeft(line, "#/ "))
			if k, v, ok := strings.Cut(comment, ":"); ok {
				key := strings.ToLower(strings.TrimSpace(k))
				val := strings.TrimSpace(v)
				// Strip trailing inline comment on header values.
				if idx := strings.Index(val, " #"); idx > 0 {
					val = strings.TrimSpace(val[:idx])
				}
				switch key {
				case "persona", "身份", "博主身份":
					meta.Persona = val
				case "default_count", "defaultcount", "默认张数":
					if n, err := strconv.Atoi(val); err == nil && n > 0 {
						meta.DefaultCount = clampBatchImageCount(n, effDefault)
						effDefault = meta.DefaultCount
					}
				case "style_strategy", "stylestrategy", "风格策略":
					meta.StyleStrategy = NormalizeStyleStrategy(val)
				}
			}
			continue
		}

		// Split by pipe (half-width or full-width) or tab.
		normalizedSep := strings.ReplaceAll(line, "｜", "|")
		var cols []string
		if strings.Contains(normalizedSep, "|") {
			cols = strings.Split(normalizedSep, "|")
		} else if strings.Contains(normalizedSep, "\t") {
			cols = strings.Split(normalizedSep, "\t")
		} else {
			cols = []string{normalizedSep}
		}

		topic := strings.TrimSpace(cols[0])
		if topic == "" {
			continue
		}
		count := 0
		styleOverride := ""

		if len(cols) >= 2 {
			c1 := strings.TrimSpace(cols[1])
			if m := rePureNumber.FindStringSubmatch(c1); len(m) == 2 {
				if n, err := strconv.Atoi(m[1]); err == nil {
					count = n
				}
			} else if reStyleCodeToken.MatchString(c1) {
				styleOverride = c1
			}
		}
		if len(cols) >= 3 {
			c2 := strings.TrimSpace(cols[2])
			if c2 != "" {
				styleOverride = c2
			}
		}
		if count == 0 {
			if m := reInlineCountSuffix.FindStringSubmatch(topic); len(m) == 2 {
				if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 && n <= 12 {
					count = n
					trimmed := strings.TrimSpace(topic[:len(topic)-len(m[0])])
					if trimmed != "" {
						topic = trimmed
					}
				}
			}
		}

		items = append(items, BatchTopicItem{
			ID:            "tp_" + newShortID(),
			Index:         len(items),
			Topic:         topic,
			ImageCount:    clampBatchImageCount(count, effDefault),
			StyleOverride: styleOverride,
			Enabled:       true,
			Status:        "pending",
		})
	}
	return items, meta
}

// FormatTopicsText renders batch topics to the line-based plain-text file format.
func FormatTopicsText(personaLabel string, defaultCount int, styleStrategy string, items []BatchTopicItem) string {
	defCnt := clampBatchImageCount(defaultCount, 6)
	var b strings.Builder
	b.WriteString("# 手绘风 · 小红书批量选题清单\n")
	if strings.TrimSpace(personaLabel) != "" {
		b.WriteString("# persona: " + strings.TrimSpace(personaLabel) + "\n")
	}
	b.WriteString(fmt.Sprintf("# default_count: %d\n", defCnt))
	if strings.TrimSpace(styleStrategy) != "" {
		b.WriteString("# style_strategy: " + NormalizeStyleStrategy(styleStrategy) + "\n")
	}
	b.WriteString("# 格式：每行一个主题，用 | 分隔图片张数与可选画风编号（例如：秋季显瘦大衣避坑 | 6 | FA-002）\n\n")
	for _, it := range items {
		t := strings.TrimSpace(strings.ReplaceAll(it.Topic, "\n", " "))
		if t == "" {
			continue
		}
		cnt := clampBatchImageCount(it.ImageCount, defCnt)
		style := strings.TrimSpace(it.StyleOverride)
		if style != "" {
			b.WriteString(fmt.Sprintf("%s | %d | %s\n", t, cnt, style))
		} else {
			b.WriteString(fmt.Sprintf("%s | %d\n", t, cnt))
		}
	}
	return b.String()
}

func topicNormKey(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

// MergeBatchTopicItems merges an edited or re-imported topic list into existing
// items without clobbering topics that have already completed or produced runs/posts.
func MergeBatchTopicItems(existing, incoming []BatchTopicItem, defaultCount int) []BatchTopicItem {
	byID := map[string]BatchTopicItem{}
	byKey := map[string]BatchTopicItem{}
	for _, ex := range existing {
		if ex.ID != "" {
			byID[ex.ID] = ex
		}
		if k := topicNormKey(ex.Topic); k != "" {
			if _, exists := byKey[k]; !exists {
				byKey[k] = ex
			}
		}
	}

	used := map[string]bool{}
	var out []BatchTopicItem

	for _, inc := range incoming {
		topic := strings.TrimSpace(inc.Topic)
		if topic == "" {
			continue
		}
		var prev BatchTopicItem
		var found bool
		if inc.ID != "" {
			if ex, ok := byID[inc.ID]; ok && !used[ex.ID] {
				prev, found = ex, true
			}
		}
		if !found {
			if ex, ok := byKey[topicNormKey(topic)]; ok && !used[ex.ID] {
				prev, found = ex, true
			}
		}
		if found {
			used[prev.ID] = true
			// Completed or in-progress items keep their persisted artifacts intact.
			// Allow updating PlanSlides on completed items so users can refine long
			// on-image copy and trigger a fresh redraw without losing history (#304).
			if prev.Status == "done" {
				if len(inc.PlanSlides) > 0 {
					prev.PlanSlides = inc.PlanSlides
					for sIdx := range prev.PlanSlides {
						prev.PlanSlides[sIdx].Index = sIdx
					}
					prev.ImageCount = clampBatchImageCount(len(prev.PlanSlides), defaultCount)
				}
				out = append(out, prev)
				continue
			}
			if prev.Status == "generating" || prev.Status == "copywriting" || prev.Status == "assembling" {
				out = append(out, prev)
				continue
			}
			merged := prev
			merged.Topic = topic
			if strings.TrimSpace(inc.Angle) != "" {
				merged.Angle = strings.TrimSpace(inc.Angle)
			}
			merged.ImageCount = clampBatchImageCount(inc.ImageCount, defaultCount)
			nextOverride := strings.TrimSpace(inc.StyleOverride)
			if !strings.EqualFold(merged.StyleOverride, nextOverride) {
				merged.ResolvedStyle = ""
				merged.StyleReason = ""
			}
			merged.StyleOverride = nextOverride
			merged.Enabled = inc.Enabled
			if !merged.Enabled && (merged.Status == "pending" || merged.Status == "plan_ready") {
				merged.Status = "skipped"
			} else if merged.Enabled && merged.Status == "skipped" {
				merged.Status = "pending"
			}
			if len(inc.PlanSlides) > 0 {
				merged.PlanSlides = inc.PlanSlides
				for sIdx := range merged.PlanSlides {
					merged.PlanSlides[sIdx].Index = sIdx
				}
				merged.ImageCount = clampBatchImageCount(len(merged.PlanSlides), defaultCount)
			}
			out = append(out, merged)
			continue
		}

		ni := inc
		if strings.TrimSpace(ni.ID) == "" {
			ni.ID = "tp_" + newShortID()
		}
		ni.Topic = topic
		ni.ImageCount = clampBatchImageCount(ni.ImageCount, defaultCount)
		ni.StyleOverride = strings.TrimSpace(ni.StyleOverride)
		if ni.Enabled {
			ni.Status = "pending"
		} else {
			ni.Status = "skipped"
		}
		out = append(out, ni)
	}

	// Preserve any previously completed items that were omitted from a partial re-import.
	for _, ex := range existing {
		if !used[ex.ID] && ex.Status == "done" {
			out = append(out, ex)
		}
	}

	for i := range out {
		out[i].Index = i
	}
	return out
}
