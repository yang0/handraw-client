package server

import (
	"fmt"
	"strings"
)

const (
	writerPersonaDocKind = "writer_persona"
	writerSampleDocKind  = "writer_sample"
)

// WriterSkeleton represents one distilled narrative / argumentation structure.
type WriterSkeleton struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Steps   string `json:"steps"`
	BestFor string `json:"bestFor,omitempty"`
}

// WriterAnchorExcerpt stores a verbatim high-signal few-shot paragraph from positive samples.
type WriterAnchorExcerpt struct {
	SampleID string `json:"sampleId,omitempty"`
	Title    string `json:"title"`
	Excerpt  string `json:"excerpt"`
	Why      string `json:"why,omitempty"`
}

// WriterVersion preserves a rollback snapshot whenever the writer SKILL.md is compiled or calibrated.
type WriterVersion struct {
	Version      int                   `json:"version"`
	CompiledAt   string                `json:"compiledAt"`
	Changelog    string                `json:"changelog,omitempty"`
	VoiceSummary string                `json:"voiceSummary,omitempty"`
	ReaderStance string                `json:"readerStance,omitempty"`
	Skeletons    []WriterSkeleton      `json:"skeletons,omitempty"`
	AntiPatterns []string              `json:"antiPatterns,omitempty"`
	BannedWords  []string              `json:"bannedWords,omitempty"`
	CustomRules  []string              `json:"customRules,omitempty"`
	Anchors      []WriterAnchorExcerpt `json:"anchors,omitempty"`
	CompiledMD   string                `json:"compiledMd"`
}

// WriterPersonaDoc is one distilled writing-style persona compiled to a white-box SKILL.md (#879).
type WriterPersonaDoc struct {
	ID                string                `json:"id"`
	Slug              string                `json:"slug"`
	Name              string                `json:"name"`
	Platform          string                `json:"platform"` // wechat_article | xiaohongshu | x | video_script | general
	Bio               string                `json:"bio,omitempty"`
	Audience          string                `json:"audience,omitempty"`
	Version           int                   `json:"version"`
	SkillID           string                `json:"skillId"`
	BuiltinTemplateID string                `json:"builtinTemplateId,omitempty"`
	VoiceSummary      string                `json:"voiceSummary"`
	ReaderStance      string                `json:"readerStance"`
	RhythmRules       []string              `json:"rhythmRules,omitempty"`
	Skeletons         []WriterSkeleton      `json:"skeletons,omitempty"`
	Anchors           []WriterAnchorExcerpt `json:"anchors,omitempty"`
	AntiPatterns      []string              `json:"antiPatterns,omitempty"`
	BannedWords       []string              `json:"bannedWords,omitempty"`
	CustomRules       []string              `json:"customRules,omitempty"`
	BenchmarkTopics   []string              `json:"benchmarkTopics,omitempty"`
	Metrics           WriterStyleMetrics    `json:"metrics"`
	CompiledMD        string                `json:"compiledMd"`
	LastChangelog     string                `json:"lastChangelog,omitempty"`
	Versions          []WriterVersion       `json:"versions,omitempty"`
	PositiveCount     int                   `json:"positiveCount,omitempty"`
	NegativeCount     int                   `json:"negativeCount,omitempty"`
	CreatedAt         string                `json:"createdAt"`
	UpdatedAt         string                `json:"updatedAt"`
}

// WriterGeneCard is the Map-stage structured writing DNA extracted from one sample.
type WriterGeneCard struct {
	OpeningHook       string `json:"openingHook"`
	StructureSkeleton string `json:"structureSkeleton"`
	ReaderStance      string `json:"readerStance"`
	VoiceTraits       string `json:"voiceTraits"`
	EndingStyle       string `json:"endingStyle,omitempty"`
	AnchorExcerpt     string `json:"anchorExcerpt,omitempty"`
	WhyVerdict        string `json:"whyVerdict,omitempty"`
}

// WriterSampleDoc is one positive or negative sample fed into a WriterPersonaDoc.
type WriterSampleDoc struct {
	ID           string             `json:"id"`
	WriterID     string             `json:"writerId"`
	IsPositive   bool               `json:"isPositive"`
	SourceType   string             `json:"sourceType"` // vault | viral | url | text
	SourceID     string             `json:"sourceId,omitempty"`
	SourceURL    string             `json:"sourceUrl,omitempty"`
	Title        string             `json:"title"`
	Content      string             `json:"content"`
	ReasonTags   []string           `json:"reasonTags,omitempty"`
	UserNote     string             `json:"userNote,omitempty"`
	Metrics      WriterStyleMetrics `json:"metrics"`
	Gene         WriterGeneCard     `json:"gene"`
	DriftWarning string             `json:"driftWarning,omitempty"`
	CreatedAt    string             `json:"createdAt"`
	UpdatedAt    string             `json:"updatedAt"`
}

// WriterLightItem is one traffic-light check in the 4D audition audit.
type WriterLightItem struct {
	Status string `json:"status"` // green | yellow | red
	Reason string `json:"reason"`
	FixTip string `json:"fixTip,omitempty"`
}

// WriterFourLights holds the 4 writing-specific falsifiable checks.
type WriterFourLights struct {
	VoiceMatch  WriterLightItem `json:"voiceMatch"`
	NoAISlop    WriterLightItem `json:"noAISlop"`
	RhythmFit   WriterLightItem `json:"rhythmFit"`
	OpeningHook WriterLightItem `json:"openingHook"`
}

// WriterAuditionResult is returned by POST /api/writers/{id}/audition.
type WriterAuditionResult struct {
	Version    int                `json:"version,omitempty"`
	Topic      string             `json:"topic"`
	SampleText string             `json:"sampleText"`
	Metrics    WriterStyleMetrics `json:"metrics"`
	Lights     WriterFourLights   `json:"lights"`
	Model      string             `json:"model,omitempty"`
}

// WriterBuiltinTemplate is a cold-start persona template ready to clone in 1 click.
type WriterBuiltinTemplate struct {
	ID           string                `json:"id"`
	Name         string                `json:"name"`
	Platform     string                `json:"platform"`
	Bio          string                `json:"bio"`
	Audience     string                `json:"audience"`
	VoiceSummary string                `json:"voiceSummary"`
	ReaderStance string                `json:"readerStance"`
	RhythmRules  []string              `json:"rhythmRules"`
	Skeletons    []WriterSkeleton      `json:"skeletons"`
	Anchors      []WriterAnchorExcerpt `json:"anchors"`
	AntiPatterns []string              `json:"antiPatterns"`
	BannedWords  []string              `json:"bannedWords"`
	Metrics      WriterStyleMetrics    `json:"metrics"`
}

func builtinWriterTemplates() []WriterBuiltinTemplate {
	return []WriterBuiltinTemplate{
		{
			ID:           "columnist_restraint",
			Name:         "克制深度专栏作者",
			Platform:     "wechat_article",
			Bio:          "适合公众号长文、商业与科技深度拆解：先给具体切口与反常识判断，克制留白，绝不煽情。",
			Audience:     "追求信息密度与独立判断的职场人、创业者、行业从业者",
			VoiceSummary: "冷静、克制、重证据与机制推演；用短句定调、中长句展开因果，不喊口号不卖焦虑。",
			ReaderStance: "把读者当成聪明的同行对话，平视交流，不居高临下说教，也不讨好式卖萌。",
			RhythmRules: []string{
				"前 120 字内必须落在一个具体事件、反常数据或清晰判断上，严禁宏观背景套话",
				"平均句长控制在 18–26 字，关键结论单独成短句（≤15 字）留白",
				"每段控制在 3–5 句，手机阅读不出现密闭文字墙",
				"结尾克制收束在事实推演或留一个值得思考的现实问题，拒绝强行升华鸡汤",
			},
			Skeletons: []WriterSkeleton{
				{ID: "sk1", Name: "反常现象 → 机制拆解 → 边界判断", Steps: "具体细节切入 → 点破表象误区 → 拆 2-3 层真实驱动机制 → 指出适用边界与代价", BestFor: "商业模式/产品分析"},
				{ID: "sk2", Name: "历史对照 → 当下变量 → 推演结论", Steps: "抛出当前热议问题 → 拉出历史上同构案例 → 对比唯一变化的核心变量 → 给出冷静判断", BestFor: "行业趋势/AI观察"},
			},
			Anchors: []WriterAnchorExcerpt{
				{
					Title:   "专栏开篇示范",
					Excerpt: "大多数人以为效率工具输在功能不够多，其实恰恰相反。过去三年我看过十几个团队上新系统，最后被员工悄悄弃用的，几乎都是按钮最全的那一套。原因很朴素：多一个选项，就多一次犹豫。",
					Why:     "第一句反常识定调 + 具体观察支撑 + 冒号短句点破机制",
				},
			},
			AntiPatterns: []string{
				"禁止以「随着时代发展 / 在这个快节奏的社会 / 近年来」开头",
				"禁止使用「总而言之 / 综上所述 / 值得注意的是 / 是一把双刃剑」等 AI 过渡套话",
				"禁止在结尾强行上价值或喊口号（如「让我们一起拥抱未来」）",
			},
			BannedWords: []string{"值得注意的是", "总而言之", "综上所述", "赋能", "抓手", "闭环", "底层逻辑", "降维打击", "是一把双刃剑"},
			Metrics: WriterStyleMetrics{
				AvgSentenceLen: 21, ShortSentenceRatio: 0.35, AvgParagraphLen: 75,
				VoiceLabel: "冷静客观视角", RhythmLabel: "长短交错稳健",
			},
		},
		{
			ID:           "friend_spoken",
			Name:         "平视朋友口播干货",
			Platform:     "xiaohongshu",
			Bio:          "适合小红书图文正文与短视频口播：短句高呼吸感、像懂行的朋友当面支招，接地气且有实操细节。",
			Audience:     "想省时间、直接拿可抄作业方案的年轻用户与创作者",
			VoiceSummary: "真诚松弛、口语自然、一针见血；善用「说白了 / 踩过最惨的坑 / 直接抄这个」拉近距离。",
			ReaderStance: "刚踩完坑回来分享经验的靠谱朋友，绝不装专家，不端架子。",
			RhythmRules: []string{
				"平均句长控制在 10–16 字，短句占比超过 50%，读起来像真人在说话",
				"每 1–2 句就换行，留出手机端一眼扫完的呼吸感",
				"每个建议必须带具体数字、具体动作或真实踩坑画面，不说抽象大词",
			},
			Skeletons: []WriterSkeleton{
				{ID: "sk1", Name: "踩坑自嘲 → 3 个真动作 → 立刻能用的口诀", Steps: "先说自己踩过的坑 → 拆 3 步极简实操（每步带具体例子） → 一句话收口", BestFor: "小红书避坑/经验贴"},
				{ID: "sk2", Name: "灵魂提问 → 对比前后 → 极简抄作业", Steps: "用读者正在烦的场景发问 → 对比做错 vs 做对的直观差异 → 给出直接照抄清单", BestFor: "短视频口播/图文教程"},
			},
			Anchors: []WriterAnchorExcerpt{
				{
					Title:   "朋友支招口吻示范",
					Excerpt: "真的别再一上来就写三千字大纲了。我之前也这样，折腾两小时，正文一行没动。后来换了个笨办法：先花三分钟把你最想吐槽的那句话写下来，剩下的全围着它举例子，反而半小时就写完了。",
					Why:     "第一人称自嘲切入 + 短句节奏 + 具体可执行的动作",
				},
			},
			AntiPatterns: []string{
				"禁止使用书面八股连接词（如「其次 / 此外 / 综上所述 / 值得注意的是」）",
				"禁止出现超过 4 行的密闭长段",
				"禁止说教式命令语气，多用亲身实测分享口吻",
			},
			BannedWords: []string{"值得注意的是", "总而言之", "综上所述", "不仅如此", "不可否认", "赋能", "闭环", "显而易见"},
			Metrics: WriterStyleMetrics{
				AvgSentenceLen: 13.5, ShortSentenceRatio: 0.58, AvgParagraphLen: 38,
				VoiceLabel: "我与你对话感", RhythmLabel: "短平快高呼吸感",
			},
		},
		{
			ID:           "sharp_observer",
			Name:         "冷峻犀利观察员",
			Platform:     "x",
			Bio:          "适合 X / Twitter 观点贴、长推文与热点评论：第一句亮底牌、高信息密度、零情绪废话。",
			Audience:     "关注 AI、地缘、金融、产业链与一线技术动态的高密度信息读者",
			VoiceSummary: "刀锋般凝练、逻辑直给、擅长用一句话戳穿叙事泡沫；偏好事实、时间线与利益链条。",
			ReaderStance: "一线冷静观察者：只给硬信号、反直觉视角与推导链，不替读者情绪表态。",
			RhythmRules: []string{
				"第一句即核心判断，禁止任何寒暄或铺垫",
				"能用 15 字说清绝不用 30 字，删除一切修饰性副词与空洞感叹号",
				"观点必须紧跟具体数据、时间点或产业链节点支撑",
			},
			Skeletons: []WriterSkeleton{
				{ID: "sk1", Name: "亮底牌 → 3 条硬事实 → 隐含推演", Steps: "一句话核心判断 → 列出 3 个被忽略的关键事实/数据 → 推演 6-12 个月后的二阶影响", BestFor: "X 长推文/热点拆解"},
			},
			Anchors: []WriterAnchorExcerpt{
				{
					Title:   "高密度短评示范",
					Excerpt: "这轮竞争根本不是模型参数之争，而是分发入口与工作流粘性之争。模型能力每隔四个月就会被追平一次，但用户留在本地的工作流数据不会轻易迁移。谁先接管日常高频动作，谁就拿到了定价权。",
					Why:     "开篇直接掀桌子定性 + 因果链严密 + 零水分",
				},
			},
			AntiPatterns: []string{
				"禁止感叹号连发与震惊体情绪词",
				"禁止「一方面……另一方面……」两头讨好式和稀泥结论",
				"禁止套用咨询报告黑话（赋能/抓手/生态化反）",
			},
			BannedWords: []string{"值得注意的是", "总而言之", "是一把双刃剑", "赋能", "抓手", "闭环", "震惊", "太炸裂了"},
			Metrics: WriterStyleMetrics{
				AvgSentenceLen: 17, ShortSentenceRatio: 0.45, AvgParagraphLen: 52,
				VoiceLabel: "冷静客观视角", RhythmLabel: "长短交错稳健",
			},
		},
		{
			ID:           "visual_storyteller",
			Name:         "画面感故事叙事者",
			Platform:     "wechat_article",
			Bio:          "适合个人经历、人物故事、品牌软文与情绪共鸣长文：白描细节先行，让画面自己说话。",
			Audience:     "喜欢有温度、有画面感真实故事的公众号与小红书读者",
			VoiceSummary: "克制温柔、细节精准、像胶片镜头缓缓推进；用动作、光线、物件和对话表达情绪，而不是直接说“我很感动/我很焦虑”。",
			ReaderStance: "坐在你对面慢慢讲一件事的同行者，留白给读者自己感受。",
			RhythmRules: []string{
				"开篇必须是一个有时间、地点、动作或对话的具体画面，禁止先讲道理",
				"严禁直接贴情绪形容词（如“无比悲伤/非常激动”），改写为可见的微动作或环境细节",
				"长短句结合制造叙事停顿，转折处用极短句（5–10 字）定格",
			},
			Skeletons: []WriterSkeleton{
				{ID: "sk1", Name: "定格画面 → 回溯冲突 → 微小转折 → 余韵收尾", Steps: "眼前具体一幕 → 带出背后的矛盾与挣扎 → 一个不起眼的真实细节带来松动 → 回到画面收尾不点破", BestFor: "人物故事/个人复盘"},
			},
			Anchors: []WriterAnchorExcerpt{
				{
					Title:   "白描开篇示范",
					Excerpt: "凌晨一点半，工位上只剩他一台屏幕还亮着。桌上那杯冰美式已经化成了淡褐色的水，杯壁凝出一圈水珠，顺着便利贴的边角洇开。他盯着光标闪了三分钟，把刚写完的辞职信又全选删掉了。",
					Why:     "零情绪词，全靠冰美式、水珠、光标、删除动作把情绪拉满",
				},
			},
			AntiPatterns: []string{
				"禁止在故事结尾强行总结「人生就像……」「这件事教会了我三个道理」",
				"禁止堆砌华丽排比句和散文腔空词",
			},
			BannedWords: []string{"值得注意的是", "总而言之", "综上所述", "人生就像", "让我们一起", "毋庸置疑"},
			Metrics: WriterStyleMetrics{
				AvgSentenceLen: 19, ShortSentenceRatio: 0.42, AvgParagraphLen: 64,
				VoiceLabel: "第一人称自述", RhythmLabel: "长短交错稳健",
			},
		},
		{
			ID:           "minimal_tutorial",
			Name:         "极简实战教程派",
			Platform:     "general",
			Bio:          "适合软件教程、AI 工作流拆解、避坑手册：结论前置、步骤原子化、每个坑都有验证过的解法。",
			Audience:     "照着步骤马上就要跑通结果的实操型用户",
			VoiceSummary: "干净利落、零废话、结构透明；先说能做成什么、耗时几分钟、需要准备什么，再给一步一图/一命令的清晰操作。",
			ReaderStance: "坐在旁边手把手带你跑通一次的资深工程师/老手。",
			RhythmRules: []string{
				"开篇 3 行内说清：解决什么具体问题 + 最终效果 + 前置条件",
				"每个操作步骤只做 1 个明确动作，关键参数/路径/按钮名用粗体或行内代码标出",
				"遇到容易踩坑的地方直接用「避坑提示」一行写明症状与解法",
			},
			Skeletons: []WriterSkeleton{
				{ID: "sk1", Name: "效果前置 → 准备清单 → 原子步骤 → 常见报错速查", Steps: "1 句话给结果 → 列出前置依赖 → 3-6 步清晰动作 → 附 2-3 个真实踩坑排查", BestFor: "操作教程/效率指南"},
			},
			Anchors: []WriterAnchorExcerpt{
				{
					Title:   "实操开篇示范",
					Excerpt: "如果你在配置本地模型时总是卡在 401 报错，按下面 3 步检查，通常 2 分钟就能定位。不用重装软件，也先别换 Key——八成是 BaseURL 末尾少写了 `/v1`。",
					Why:     "直击症状 + 给出预期耗时 + 直接抛出最高频根因",
				},
			},
			AntiPatterns: []string{
				"禁止在教程开头大段科普背景历史",
				"禁止用「简单配置一下即可」「按提示操作」等模糊跳过步骤的表述",
			},
			BannedWords: []string{"值得注意的是", "总而言之", "综上所述", "简单配置一下即可", "赋能", "闭环"},
			Metrics: WriterStyleMetrics{
				AvgSentenceLen: 16, ShortSentenceRatio: 0.46, AvgParagraphLen: 48,
				VoiceLabel: "第二人称直接对话", RhythmLabel: "短平快高呼吸感",
			},
		},
	}
}

func slugifyWriterName(name, fallbackID string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
		} else if r == '-' || r == '_' || r == ' ' {
			if sb.Len() > 0 && sb.String()[sb.Len()-1] != '-' {
				sb.WriteByte('-')
			}
		}
	}
	s := strings.Trim(sb.String(), "-")
	if len(s) < 3 {
		tail := strings.TrimPrefix(strings.ToLower(fallbackID), "wr_")
		if len(tail) > 10 {
			tail = tail[:10]
		}
		if tail == "" {
			tail = "custom"
		}
		if s != "" {
			s = s + "-" + tail
		} else {
			s = tail
		}
	}
	if len(s) > 28 {
		s = strings.TrimRight(s[:28], "-")
	}
	return s
}

// renderWriterSkillMD compiles a WriterPersonaDoc into a clean, white-box,
// directly executable SKILL.md compatible with Handraw Skills & external agents (#879).
func renderWriterSkillMD(w *WriterPersonaDoc) string {
	if w == nil {
		return ""
	}
	desc := fmt.Sprintf("个人蒸馏写作分身「%s」（%s · v%d）— 锁定文风语感、句式节奏与反 AI 味纪律。",
		w.Name, firstStr(w.Platform, "general"), maxInt(1, w.Version))

	var sb strings.Builder
	sb.WriteString("---\n")
	sb.WriteString(fmt.Sprintf("name: %s\n", firstStr(w.SkillID, "writer-custom")))
	sb.WriteString(fmt.Sprintf("description: %q\n", desc))
	sb.WriteString("tags:\n  - writer-persona\n")
	if p := strings.TrimSpace(w.Platform); p != "" {
		sb.WriteString(fmt.Sprintf("  - %s\n", p))
	}
	sb.WriteString("---\n\n")
	sb.WriteString(fmt.Sprintf("# 写作分身：%s（v%d）\n\n", w.Name, maxInt(1, w.Version)))
	if strings.TrimSpace(w.Bio) != "" {
		sb.WriteString(strings.TrimSpace(w.Bio) + "\n\n")
	}

	sb.WriteString("## 1. 身份定位与读者关系\n")
	if strings.TrimSpace(w.VoiceSummary) != "" {
		sb.WriteString("- **核心语感**：" + strings.TrimSpace(w.VoiceSummary) + "\n")
	}
	if strings.TrimSpace(w.ReaderStance) != "" {
		sb.WriteString("- **读者站位**：" + strings.TrimSpace(w.ReaderStance) + "\n")
	}
	if strings.TrimSpace(w.Audience) != "" {
		sb.WriteString("- **目标读者**：" + strings.TrimSpace(w.Audience) + "\n")
	}
	sb.WriteString("\n")

	sb.WriteString("## 2. 量化节奏铁律\n")
	if w.Metrics.AvgSentenceLen > 0 {
		sb.WriteString(fmt.Sprintf("- **实测文风指纹目标**：平均句长约 **%.1f 字**、短句（≤15字）占比约 **%.0f%%**、平均段长约 **%.0f 字**、人称偏向 **%s**（%s）。\n",
			w.Metrics.AvgSentenceLen, w.Metrics.ShortSentenceRatio*100, w.Metrics.AvgParagraphLen,
			firstStr(w.Metrics.VoiceLabel, "自然人称"), firstStr(w.Metrics.RhythmLabel, "长短交错")))
		if len(w.Metrics.TopTransitions) > 0 {
			sb.WriteString("- **常用自然转折词**：" + strings.Join(w.Metrics.TopTransitions, "、") + "\n")
		}
	}
	for _, r := range w.RhythmRules {
		if t := strings.TrimSpace(r); t != "" {
			sb.WriteString("- " + t + "\n")
		}
	}
	sb.WriteString("\n")

	if len(w.Skeletons) > 0 {
		sb.WriteString("## 3. 常用叙事与论证骨架\n")
		for i, sk := range w.Skeletons {
			line := fmt.Sprintf("%d. **%s**：%s", i+1, strings.TrimSpace(sk.Name), strings.TrimSpace(sk.Steps))
			if strings.TrimSpace(sk.BestFor) != "" {
				line += fmt.Sprintf("（适用：%s）", strings.TrimSpace(sk.BestFor))
			}
			sb.WriteString(line + "\n")
		}
		sb.WriteString("\n")
	}

	if len(w.Anchors) > 0 {
		sb.WriteString("## 4. 原生风格锚点（对齐真实语感，模仿神韵而非抄原句）\n")
		for i, a := range w.Anchors {
			if strings.TrimSpace(a.Excerpt) == "" {
				continue
			}
			sb.WriteString(fmt.Sprintf("### 范例 %d：%s\n", i+1, firstStr(strings.TrimSpace(a.Title), "代表段落")))
			sb.WriteString("> " + strings.ReplaceAll(strings.TrimSpace(a.Excerpt), "\n", "\n> ") + "\n")
			if strings.TrimSpace(a.Why) != "" {
				sb.WriteString("要点：" + strings.TrimSpace(a.Why) + "\n")
			}
			sb.WriteString("\n")
		}
	}

	sb.WriteString("## 5. 一票否决红线与禁用词（Anti-Patterns）\n")
	for _, ap := range w.AntiPatterns {
		if t := strings.TrimSpace(ap); t != "" {
			sb.WriteString("- ❌ " + t + "\n")
		}
	}
	for _, cr := range w.CustomRules {
		if t := strings.TrimSpace(cr); t != "" {
			sb.WriteString("- 📌 [用户铁律] " + t + "\n")
		}
	}
	if len(w.BannedWords) > 0 {
		sb.WriteString("- 🚫 **严禁出现以下词汇/套话**：" + strings.Join(dedupeNonEmptyStrings(w.BannedWords), "、") + "\n")
	}
	return strings.TrimSpace(sb.String()) + "\n"
}
