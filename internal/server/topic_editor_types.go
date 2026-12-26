package server

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/yang0/handraw-client/internal/skills"
)

const (
	topicEditorDocKind  = "topic_editor"
	topicSampleDocKind  = "topic_sample"
	topicSessionDocKind = "topic_session"
)

// TopicPattern represents one distilled repeatable viral formula bound to Handraw visual recipes (#822).
type TopicPattern struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Formula         string   `json:"formula"`
	BestFor         string   `json:"bestFor,omitempty"`
	PreferredLayout string   `json:"preferredLayout,omitempty"`
	PreferredStyles []string `json:"preferredStyles,omitempty"`
	PageRange       string   `json:"pageRange,omitempty"`
	Weight          float64  `json:"weight,omitempty"`
	ExampleTitle    string   `json:"exampleTitle,omitempty"`
}

// TopicAnchorRef stores a compressed few-shot calibration anchor embedded in compiled SKILL.md.
type TopicAnchorRef struct {
	SampleID   string `json:"sampleId,omitempty"`
	IsPositive bool   `json:"isPositive"`
	Title      string `json:"title"`
	Takeaway   string `json:"takeaway"`
}

// TopicEditorVersion keeps a rollback snapshot whenever the editor SKILL.md is compiled.
type TopicEditorVersion struct {
	Version       int              `json:"version"`
	CompiledAt    string           `json:"compiledAt"`
	Changelog     string           `json:"changelog,omitempty"`
	TasteProfile  string           `json:"tasteProfile,omitempty"`
	Patterns      []TopicPattern   `json:"patterns,omitempty"`
	AntiPatterns  []string         `json:"antiPatterns,omitempty"`
	CustomRules   []string         `json:"customRules,omitempty"`
	AnchorSamples []TopicAnchorRef `json:"anchorSamples,omitempty"`
	CompiledMD    string           `json:"compiledMd"`
}

// RejectedTopicEntry stores a user-rejected topic with 2-gram tokens for transparent penalty scoring.
type RejectedTopicEntry struct {
	Title     string   `json:"title"`
	Reason    string   `json:"reason,omitempty"`
	Bigrams   []string `json:"bigrams,omitempty"`
	CreatedAt string   `json:"createdAt"`
}

// TopicEditorDoc is one persona-scoped viral topic editor skill compiled from user samples & outcomes.
type TopicEditorDoc struct {
	ID                   string               `json:"id"`
	Slug                 string               `json:"slug"`
	Name                 string               `json:"name"`
	Platform             string               `json:"platform"` // xiaohongshu | wechat_article | x | douyin
	Niche                string               `json:"niche"`
	Audience             string               `json:"audience,omitempty"`
	Goal                 string               `json:"goal,omitempty"` // followers | traffic | authority | conversion
	Version              int                  `json:"version"`
	RestoredFrom         int                  `json:"restoredFrom,omitempty"`
	SkillID              string               `json:"skillId"`
	BuiltinTemplateID    string               `json:"builtinTemplateId,omitempty"`
	TasteProfile         string               `json:"tasteProfile"`
	Patterns             []TopicPattern       `json:"patterns"`
	AntiPatterns         []string             `json:"antiPatterns"`
	CustomRules          []string             `json:"customRules,omitempty"`
	BenchmarkInputs      []string             `json:"benchmarkInputs,omitempty"`
	AnchorSamples        []TopicAnchorRef     `json:"anchorSamples,omitempty"`
	CompiledMD           string               `json:"compiledMd"`
	LastChangelog        string               `json:"lastChangelog,omitempty"`
	Versions             []TopicEditorVersion `json:"versions,omitempty"`
	RejectedTopics       []RejectedTopicEntry `json:"rejectedTopics,omitempty"`
	FeedbackSinceCompile int                  `json:"feedbackSinceCompile"`
	PositiveCount        int                  `json:"positiveCount,omitempty"`
	NegativeCount        int                  `json:"negativeCount,omitempty"`
	CreatedAt            string               `json:"createdAt"`
	UpdatedAt            string               `json:"updatedAt"`
}

// TopicGeneCard is the Map-stage structured viral DNA extracted from a single sample.
type TopicGeneCard struct {
	HookPattern       string   `json:"hookPattern"`
	HumanTrigger      string   `json:"humanTrigger"`
	StructureSkeleton string   `json:"structureSkeleton"`
	VisualFit         string   `json:"visualFit"`
	RecommendedLayout string   `json:"recommendedLayout,omitempty"`
	RecommendedPages  int      `json:"recommendedPages,omitempty"`
	CommentDemands    []string `json:"commentDemands,omitempty"`
	NicheTags         []string `json:"nicheTags,omitempty"`
	WhyVerdict        string   `json:"whyVerdict,omitempty"`
	TopicBigrams      []string `json:"topicBigrams,omitempty"`
}

// TopicSampleDoc is one positive or negative training example fed into a TopicEditorDoc.
type TopicSampleDoc struct {
	ID            string        `json:"id"`
	EditorID      string        `json:"editorId"`
	IsPositive    bool          `json:"isPositive"`
	SourceType    string        `json:"sourceType"` // vault | radar | cloud | work | screenshot | manual
	SourceID      string        `json:"sourceId,omitempty"`
	Platform      string        `json:"platform,omitempty"`
	Title         string        `json:"title"`
	Content       string        `json:"content,omitempty"`
	SourceURL     string        `json:"sourceUrl,omitempty"`
	CoverPath     string        `json:"coverPath,omitempty"`
	CoverURL      string        `json:"coverUrl,omitempty"`
	ReasonTags    []string      `json:"reasonTags,omitempty"`
	UserNote      string        `json:"userNote,omitempty"`
	Gene          TopicGeneCard `json:"gene"`
	DriftWarning  string        `json:"driftWarning,omitempty"`
	CreatedAt     string        `json:"createdAt"`
	UpdatedAt     string        `json:"updatedAt"`
}

// TopicLightItem is one check in the 4D hand-drawn falsifiable traffic-light audit.
type TopicLightItem struct {
	Status string `json:"status"` // green | yellow | red
	Reason string `json:"reason"`
	FixTip string `json:"fixTip,omitempty"`
}

// TopicFourLights holds the 4 hand-drawn editorial checks replacing vague 0-100 scores.
type TopicFourLights struct {
	Visualizable TopicLightItem `json:"visualizable"` // 能不能画出来
	Hook3s       TopicLightItem `json:"hook3s"`       // 3秒看不懂
	SaveWorthy   TopicLightItem `json:"saveWorthy"`   // 划走后不后悔
	InfoGap      TopicLightItem `json:"infoGap"`      // 是不是正确废话
}

// TopicVisualRecipe maps a topic pick directly onto Handraw styles, layouts, ratios & slides.
type TopicVisualRecipe struct {
	Platform   string   `json:"platform,omitempty"`
	Ratio      string   `json:"ratio,omitempty"`
	Layout     string   `json:"layout,omitempty"`
	LayoutKind string   `json:"layoutKind,omitempty"` // SC | IG | SB
	Style      string   `json:"style,omitempty"`
	PageCount  int      `json:"pageCount,omitempty"`
	Outline    []string `json:"outline,omitempty"`
}

// TopicPickCard is one simulated cover decision card returned by the toxic editor.
type TopicPickCard struct {
	ID                string            `json:"id"`
	Slot              string            `json:"slot"`      // primary | alt_traffic | alt_followers | alt_explore
	GoalBadge         string            `json:"goalBadge"` // 今日主推 | 拉流量·引评论 | 涨精准粉·立人设 | 20%跨界探索
	CoverTitle        string            `json:"coverTitle"`
	CoverSubtitle     string            `json:"coverSubtitle,omitempty"`
	VisualScene       string            `json:"visualScene"`
	AngleSummary      string            `json:"angleSummary,omitempty"`
	HardReason        string            `json:"hardReason"`
	MatchedPattern    string            `json:"matchedPattern,omitempty"`
	EvidenceSource    string            `json:"evidenceSource,omitempty"`
	CommentSignals    []string          `json:"commentSignals,omitempty"`
	SourceIdx         int               `json:"sourceIdx,omitempty"`
	SourceType        string            `json:"sourceType,omitempty"` // windvane | radar | vault | archive | article | works | self
	SourceID          string            `json:"sourceId,omitempty"`
	SourcePlatform    string            `json:"sourcePlatform,omitempty"`
	SourceAuthor      string            `json:"sourceAuthor,omitempty"`
	SourceTitle       string            `json:"sourceTitle,omitempty"`
	SourceURL         string            `json:"sourceUrl,omitempty"`
	SourceSummary     string            `json:"sourceSummary,omitempty"`
	SourceExcerpt     string            `json:"sourceExcerpt,omitempty"`
	SourceCoverURL    string            `json:"sourceCoverUrl,omitempty"`
	SourceLikes       int64             `json:"sourceLikes,omitempty"`
	SourceViews       int64             `json:"sourceViews,omitempty"`
	SourcePublishedAt string            `json:"sourcePublishedAt,omitempty"`
	RecommendedSpec   TopicVisualRecipe `json:"recommendedSpec"`
	Lights            TopicFourLights   `json:"lights"`
	Feedback          string            `json:"feedback,omitempty"` // accepted | rejected | ""
}

// TopicRejectedItem explains why a candidate idea was eliminated by the toxic editor.
type TopicRejectedItem struct {
	Title          string `json:"title"`
	Reason         string `json:"reason"`
	HitRule        string `json:"hitRule,omitempty"`
	FatalLight     string `json:"fatalLight,omitempty"`
	SourceIdx      int    `json:"sourceIdx,omitempty"`
	SourceType     string `json:"sourceType,omitempty"`
	SourceID       string `json:"sourceId,omitempty"`
	SourcePlatform string `json:"sourcePlatform,omitempty"`
	SourceAuthor   string `json:"sourceAuthor,omitempty"`
	SourceURL      string `json:"sourceUrl,omitempty"`
	SourceSummary  string `json:"sourceSummary,omitempty"`
	SourceExcerpt  string `json:"sourceExcerpt,omitempty"`
}

func topicCandidateExcerpt(c TopicCandidateInput, maxRunes int) string {
	raw := firstStr(strings.TrimSpace(c.FullText), strings.TrimSpace(c.Transcript), strings.TrimSpace(c.Summary))
	if raw == "" {
		return ""
	}
	return firstNRunes(raw, maxRunes)
}

func makeTopicRejectedFromCandidate(c TopicCandidateInput, reason, hitRule, fatalLight string) TopicRejectedItem {
	return TopicRejectedItem{
		Title:          firstNRunes(strings.TrimSpace(c.Title), 60),
		Reason:         reason,
		HitRule:        hitRule,
		FatalLight:     fatalLight,
		SourceType:     strings.TrimSpace(c.SourceType),
		SourceID:       strings.TrimSpace(c.ID),
		SourcePlatform: strings.TrimSpace(c.Platform),
		SourceAuthor:   strings.TrimSpace(c.AuthorName),
		SourceURL:      strings.TrimSpace(c.SourceURL),
		SourceSummary:  firstNRunes(strings.TrimSpace(c.Summary), 260),
		SourceExcerpt:  topicCandidateExcerpt(c, 1200),
	}
}

// TopicPKEntry tracks a low-cost 1-image cover trial run for A/B visual PK.
type TopicPKEntry struct {
	PickID    string `json:"pickId"`
	RunID     string `json:"runId"`
	ImagePath string `json:"imagePath,omitempty"`
	ThumbPath string `json:"thumbPath,omitempty"`
	Style     string `json:"style,omitempty"`
	Layout    string `json:"layout,omitempty"`
	Ratio     string `json:"ratio,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// TopicSessionDoc persists one decision run so users can revisit, fix lights, or run Cover PK.
type TopicSessionDoc struct {
	ID            string              `json:"id"`
	EditorID      string              `json:"editorId"`
	EditorName    string              `json:"editorName,omitempty"`
	EditorVersion int                 `json:"editorVersion,omitempty"`
	Mode          string              `json:"mode"` // filter | generate | rewrite
	InputSummary  string              `json:"inputSummary,omitempty"`
	PrimaryPick   *TopicPickCard      `json:"primaryPick,omitempty"`
	Alternatives  []TopicPickCard     `json:"alternatives,omitempty"`
	Rejected      []TopicRejectedItem `json:"rejected,omitempty"`
	PKEntries     []TopicPKEntry      `json:"pkEntries,omitempty"`
	WinningPickID string              `json:"winningPickId,omitempty"`
	ModelUsed     string              `json:"modelUsed,omitempty"`
	CreatedAt     string              `json:"createdAt"`
	UpdatedAt     string              `json:"updatedAt"`
}

// WorkOutcome stores user-marked post-publish performance on a Work (runs.meta.outcome).
type WorkOutcome struct {
	Rating        string `json:"rating"` // hot | normal | cold
	Platform      string `json:"platform,omitempty"`
	Likes         int    `json:"likes,omitempty"`
	Collects      int    `json:"collects,omitempty"`
	Note          string `json:"note,omitempty"`
	TopicEditorID string `json:"topicEditorId,omitempty"`
	PatternName   string `json:"patternName,omitempty"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
}

// TopicCandidateInput is one raw candidate passed into Filter mode or Sample Curation Workbench (#822, #878).
type TopicCandidateInput struct {
	ID               string   `json:"id,omitempty"`
	SourceType       string   `json:"sourceType,omitempty"` // radar | self | vault | archive | works | manual
	Title            string   `json:"title"`
	Summary          string   `json:"summary,omitempty"`
	FullText         string   `json:"fullText,omitempty"`
	Transcript       string   `json:"transcript,omitempty"`
	Platform         string   `json:"platform,omitempty"`
	SourceURL        string   `json:"sourceUrl,omitempty"`
	AccountID        string   `json:"accountId,omitempty"`
	AuthorName       string   `json:"authorName,omitempty"`
	Folder           string   `json:"folder,omitempty"`
	Group            string   `json:"group,omitempty"`
	AccountLearnTags []string `json:"accountLearnTags,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	CoverURL         string   `json:"coverUrl,omitempty"`
	CoverPath        string   `json:"coverPath,omitempty"`
	HasVideo         bool     `json:"hasVideo,omitempty"`
	VideoURL         string   `json:"videoUrl,omitempty"`
	VideoPath        string   `json:"videoPath,omitempty"`
	MediaType        string   `json:"mediaType,omitempty"` // video | image | text
	Likes            int64    `json:"likes,omitempty"`
	Collects         int64    `json:"collects,omitempty"`
	Views            int64    `json:"views,omitempty"`
	Comments         int64    `json:"comments,omitempty"`
	Shares           int64    `json:"shares,omitempty"`
	Outlier          float64  `json:"outlier,omitempty"`
	Growth24h        int64    `json:"growth24h,omitempty"`
	TopComments      []string `json:"topComments,omitempty"`
	PublishedAt      string   `json:"publishedAt,omitempty"`
	Rating           string   `json:"rating,omitempty"` // hot | normal | cold (for works)
	ExistingInsight  string   `json:"existingInsight,omitempty"`
	AlreadySampled   bool     `json:"alreadySampled,omitempty"`
	SampledPolarity  string   `json:"sampledPolarity,omitempty"` // positive | negative | ""
}

// TopicDecisionScope constrains candidate selection for precision filter-mode decisions (#924).
type TopicDecisionScope struct {
	Platforms     []string `json:"platforms,omitempty"`
	TimeRange     string   `json:"timeRange,omitempty"` // "" | "24h" | "3d" | "7d" | "30d"
	Query         string   `json:"query,omitempty"`
	RadarGroup    string   `json:"radarGroup,omitempty"`
	AccountID     string   `json:"accountId,omitempty"`
	VaultFolder   string   `json:"vaultFolder,omitempty"`
	ArticleFolder string   `json:"articleFolder,omitempty"`
	OnlyHot       bool     `json:"onlyHot,omitempty"`
	OnlyUnread    bool     `json:"onlyUnread,omitempty"`
	MinLikes      int64    `json:"minLikes,omitempty"`
}

func hasNarrowTopicScope(sc *TopicDecisionScope) bool {
	if sc == nil {
		return false
	}
	for _, p := range sc.Platforms {
		if s := strings.ToLower(strings.TrimSpace(p)); s != "" && s != "all" {
			return true
		}
	}
	if s := strings.TrimSpace(sc.TimeRange); s != "" && !strings.EqualFold(s, "all") {
		return true
	}
	if strings.TrimSpace(sc.Query) != "" {
		return true
	}
	if s := strings.TrimSpace(sc.RadarGroup); s != "" && !strings.EqualFold(s, "all") {
		return true
	}
	if s := strings.TrimSpace(sc.AccountID); s != "" && !strings.EqualFold(s, "all") {
		return true
	}
	if s := strings.TrimSpace(sc.VaultFolder); s != "" && !strings.EqualFold(s, "all") {
		return true
	}
	if s := strings.TrimSpace(sc.ArticleFolder); s != "" && !strings.EqualFold(s, "all") {
		return true
	}
	return sc.OnlyHot || sc.OnlyUnread || sc.MinLikes > 0
}

type scoredTopicCandidate struct {
	Item       TopicCandidateInput
	Score      float64
	NegPenalty float64
	DupPenalty float64
	PatternHit string
	Reason     string
}

// TopicEditorTemplate describes an out-of-the-box cold-start starter editor.
type TopicEditorTemplate struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Badge        string         `json:"badge"`
	Platform     string         `json:"platform"`
	Niche        string         `json:"niche"`
	Audience     string         `json:"audience"`
	Goal         string         `json:"goal"`
	Description  string         `json:"description"`
	TasteProfile string         `json:"tasteProfile"`
	Patterns     []TopicPattern `json:"patterns"`
	AntiPatterns []string       `json:"antiPatterns"`
}

func builtinTopicEditorTemplates() []TopicEditorTemplate {
	return []TopicEditorTemplate{
		{
			ID:           "tpl_xhs_pitfall",
			Name:         "小红书干货避坑主编",
			Badge:        "高收藏",
			Platform:     "xiaohongshu",
			Niche:        "生活与职场实用干货、避坑清单、前后对比指南",
			Audience:     "想用 30 秒拿到可保存、可照抄方案的小红书用户",
			Goal:         "followers",
			Description:  "专挑自带反差、清单感和可视化对比的选题，坚决毙掉空泛鸡汤和工作汇报体。",
			TasteProfile: "极度偏爱「具体场景 + 鲜明正反对比 + 可带走清单」，拒绝抽象说教。封面 3 秒内必须看懂痛点或数字承诺，内容必须能用手绘分栏或对比图直观画出来。",
			Patterns: []TopicPattern{
				{
					ID:              "pat_contrast",
					Name:            "正反对比避坑卡",
					Formula:         "同一具体场景下「新手踩坑做法 vs 高手正确做法」左右/上下拆解（3~5 组）",
					BestFor:         "高收藏涨精准粉",
					PreferredLayout: "IG-003",
					PreferredStyles: []string{"FA-002", "FA-018"},
					PageRange:       "5~7 页",
					Weight:          1.2,
					ExampleTitle:    "别再这样记笔记！3 个对比让你效率翻倍",
				},
				{
					ID:              "pat_checklist",
					Name:            "一图带走清单公式",
					Formula:         "限定人群/时间窗口 + 具体数字步骤/检查表（照抄就能用）",
					BestFor:         "实用收藏、搜索长尾",
					PreferredLayout: "IG-007",
					PreferredStyles: []string{"FA-002"},
					PageRange:       "4~6 页",
					Weight:          1.1,
					ExampleTitle:    "租房签合同前必查 6 件事，少看一条亏押金",
				},
				{
					ID:              "pat_myth",
					Name:            "反常识劝退预警",
					Formula:         "直接否定一个大众习以为常的错误认知 + 给出低成本替代方案",
					BestFor:         "高点击、引发评论讨论",
					PreferredLayout: "SC-014",
					PreferredStyles: []string{"FA-018", "FA-036"},
					PageRange:       "5~6 页",
					Weight:          1.0,
					ExampleTitle:    "劝退！这 4 种看似努力的习惯正在拖垮你",
				},
			},
			AntiPatterns: []string{
				"纯鸡汤说教、没有具体步骤或可带走清单的正确废话",
				"宏大抽象概念（如「谈谈成长/格局」），画面根本画不出具体场景与物件",
				"工作汇报式平淡标题（无数字、无痛点、无反差）",
				"过度夸张的假震惊体或缺乏真实细节的拼凑合集",
			},
		},
		{
			ID:           "tpl_xhs_ai_tools",
			Name:         "小红书 AI 与效率工具主编",
			Badge:        "涨粉快",
			Platform:     "xiaohongshu",
			Niche:        "AI 工作流、一人公司提效、实操案例与工具对比",
			Audience:     "想用 AI 省时间/做副业但不懂代码的职场人与创作者",
			Goal:         "followers",
			Description:  "把复杂技术翻译成“具体任务 + 省时结果 + 流程手绘图”，拒绝纯工具罗列。",
			TasteProfile: "只认「一个具体痛点任务 + 可复现的 3 步流程 + 真实前后省时对比」，讨厌把 10 个 AI 网址堆成无灵魂合集。",
			Patterns: []TopicPattern{
				{
					ID:              "pat_workflow",
					Name:            "3 步省时工作流",
					Formula:         "具体高频苦差事 + 从 X 小时缩到 Y 分钟的 3 步手绘流程图",
					BestFor:         "涨精准粉、高收藏",
					PreferredLayout: "IG-008",
					PreferredStyles: []string{"FA-002", "FA-036"},
					PageRange:       "5~7 页",
					Weight:          1.25,
					ExampleTitle:    "周报 2 小时缩到 5 分钟：我的 3 步 AI 流程",
				},
				{
					ID:              "pat_prompt_compare",
					Name:            "指令前后效果对照",
					Formula:         "普通人问法（拉胯结果） vs 进阶问法（惊艳结果）直观对照",
					BestFor:         "强信息差、高点赞收藏",
					PreferredLayout: "SC-020",
					PreferredStyles: []string{"FA-018"},
					PageRange:       "4~6 页",
					Weight:          1.15,
					ExampleTitle:    "同样用 AI 写文案，改这 2 句话质感差 10 倍",
				},
				{
					ID:              "pat_cost_truth",
					Name:            "算账型避坑实测",
					Formula:         "真金白银/耗时实测某热门 AI 玩法，算清投入产出与适用边界",
					BestFor:         "引发评论、立专业人设",
					PreferredLayout: "IG-032",
					PreferredStyles: []string{"FA-002"},
					PageRange:       "5~8 页",
					Weight:          1.0,
					ExampleTitle:    "花 200 块实测 5 款 AI 助手：这 3 个别买",
				},
			},
			AntiPatterns: []string{
				"无场景的「盘点 15 个必备 AI 神器」纯工具列表，看完不会用也不想收藏",
				"堆砌技术黑话（RAG/Agent/微调参数）却不讲普通人能做什么具体事",
				"只放软件官网截图、缺乏手绘信息图结构化提炼",
			},
		},
		{
			ID:           "tpl_wx_deep_analysis",
			Name:         "公众号深度拆解主编",
			Badge:        "高转发",
			Platform:     "wechat_article",
			Niche:        "商业逻辑、行业趋势、爆款案例与方法论深度复盘",
			Audience:     "愿意花 5 分钟读透一个现象、需要转发显品味的深度读者",
			Goal:         "authority",
			Description:  "专抓反直觉切口与结构化模型图，拒绝浅层热点搬运与口水文。",
			TasteProfile: "追求「小切口见大结构 + 一张核心机制手绘示意封面 + 3 个可迁移判断框架」，封面 2.35:1 必须一眼建立高级编辑质感。",
			Patterns: []TopicPattern{
				{
					ID:              "pat_reverse_case",
					Name:            "反常识案例拆骨",
					Formula:         "一个具体反直觉现象/数据 + 拆解背后的 3 层商业/人性机制",
					BestFor:         "高转发、立专业口碑",
					PreferredLayout: "SC-014",
					PreferredStyles: []string{"FA-002", "FD-002"},
					PageRange:       "4~6 页",
					Weight:          1.2,
					ExampleTitle:    "为什么越克制的产品，复购率反而越高？",
				},
				{
					ID:              "pat_framework",
					Name:            "一图讲透决策框架",
					Formula:         "把一个让人纠结的复杂选择，抽象成 2×2 矩阵或 4 步决策树",
					BestFor:         "高收藏、长期背书",
					PreferredLayout: "IG-032",
					PreferredStyles: []string{"FA-002", "FA-036"},
					PageRange:       "4~6 页",
					Weight:          1.15,
					ExampleTitle:    "别盲目跟风：一张图看懂今年该不该做矩阵号",
				},
				{
					ID:              "pat_trend_trap",
					Name:            "热点背后的冷思考",
					Formula:         "借当下热议事件切入，指出大家忽略的隐性成本或二阶效应",
					BestFor:         "借势拉流量、引发深度留言",
					PreferredLayout: "SC-008",
					PreferredStyles: []string{"FD-002", "FA-037"},
					PageRange:       "3~5 页",
					Weight:          1.0,
					ExampleTitle:    "全网都在追的免费玩法，真正赚钱的是卖水人",
				},
			},
			AntiPatterns: []string{
				"新闻通稿式复述事实，没有任何独家视角、对比或框架提炼",
				"情绪宣泄大于事实依据，读完记不住任何可复用的结论",
				"封面堆砌廉价大红大黄促销感，破坏公众号专栏高级感",
			},
		},
		{
			ID:           "tpl_comic_story",
			Name:         "手绘情绪漫画主编",
			Badge:        "强共鸣",
			Platform:     "xiaohongshu",
			Niche:        "都市生活共鸣、职场/亲密关系微剧场、治愈系手绘条漫",
			Audience:     "刷手机寻找情绪共鸣、爱转发给朋友/伴侣的年轻读者",
			Goal:         "traffic",
			Description:  "严守「第 1 格直接进剧情冲突」铁律，专挑有具体动作神态和反转余味的漫画选题。",
			TasteProfile: "只选有「真实生活切片 + 具体对白/微表情 + 温暖或扎心反转」的故事。漫画第 1 页绝不做海报大字封面，直接画进第 1 幕真实瞬间。",
			Patterns: []TopicPattern{
				{
					ID:              "pat_slice_twist",
					Name:            "生活切片神反转",
					Formula:         "极熟悉的小尴尬/小委屈开场 → 3 格层层递进 → 尾格温暖或扎心反转",
					BestFor:         "高点赞转发、强评论共鸣",
					PreferredLayout: "SB-006",
					PreferredStyles: []string{"FD-007", "FA-038"},
					PageRange:       "4~6 页",
					Weight:          1.25,
					ExampleTitle:    "深夜加班点外卖，备注写完我突然破防了",
				},
				{
					ID:              "pat_inner_vs_outer",
					Name:            "表面镇定 vs 内心戏",
					Formula:         "同一瞬间对照「嘴上说的话」与「脑海里的真实弹幕」",
					BestFor:         "天然视觉化、极易共鸣转发",
					PreferredLayout: "SB-003",
					PreferredStyles: []string{"FA-018", "FD-007"},
					PageRange:       "4~6 页",
					Weight:          1.15,
					ExampleTitle:    "成年人说「没事」时，脑子里到底在想什么",
				},
				{
					ID:              "pat_healing_note",
					Name:            "治愈系小确幸瞬间",
					Formula:         "具体季节/时间地点 + 角色微小善意或自我和解动作 + 1 句轻落点",
					BestFor:         "高收藏、强 IP 粉丝粘性",
					PreferredLayout: "SB-007",
					PreferredStyles: []string{"FA-038", "FB-008"},
					PageRange:       "4~5 页",
					Weight:          1.0,
					ExampleTitle:    "雨天在便利店多买的一杯热豆浆",
				},
			},
			AntiPatterns: []string{
				"在漫画第 1 页画大标题封面海报而不是直接进入故事画面",
				"全是内心独白或抽象道理，角色站着不动毫无可画的动作与物件",
				"悬浮狗血套路，缺乏真实生活细节与具体环境",
			},
		},
	}
}

func defaultRatioForTopicPlatform(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "wechat_article", "wechat":
		return "2.35:1"
	case "x", "x_article", "twitter":
		return "16:9"
	default:
		return "3:4"
	}
}

func inferLayoutKind(layoutCode string) string {
	u := strings.ToUpper(strings.TrimSpace(layoutCode))
	switch {
	case strings.HasPrefix(u, "SB-"):
		return "SB"
	case strings.HasPrefix(u, "IG-"):
		return "IG"
	default:
		return "SC"
	}
}

func normalizeTopicPlatform(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "wechat", "wechat_article", "gzh":
		return "wechat_article"
	case "x", "x_article", "twitter":
		return "x"
	case "douyin":
		return "douyin"
	default:
		return "xiaohongshu"
	}
}

func isVideoNativePlatform(platform string) bool {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "douyin", "wechat_channels", "bilibili", "youtube", "video_script":
		return true
	default:
		return false
	}
}

func detectCandidateMedia(platform, contentType, videoURL, videoPath, coverURL, coverPath string) (bool, string) {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	hasVideo := strings.TrimSpace(videoPath) != "" ||
		strings.TrimSpace(videoURL) != "" ||
		ct == "video" ||
		isVideoNativePlatform(platform)
	if hasVideo {
		return true, "video"
	}
	if ct == "image" || ct == "gallery" || strings.TrimSpace(coverURL) != "" || strings.TrimSpace(coverPath) != "" {
		return false, "image"
	}
	return false, "text"
}

func normalizeLightStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "green", "ok", "pass", "绿", "绿灯":
		return "green"
	case "red", "fail", "bad", "红", "红灯":
		return "red"
	default:
		return "yellow"
	}
}

// renderTopicEditorSkillMD renders a clean, white-box, editable SKILL.md from TopicEditorDoc (#822).
func renderTopicEditorSkillMD(ed *TopicEditorDoc) string {
	if ed == nil {
		return ""
	}
	name := firstStr(strings.TrimSpace(ed.Name), "我的爆款选题主编")
	desc := fmt.Sprintf("专属爆款选题主编（%s · v%d）：%s", firstStr(ed.Platform, "xiaohongshu"), maxInt(1, ed.Version), firstNRunes(firstStr(ed.Niche, ed.TasteProfile, "减法拍板与爆款筛选"), 90))
	var sb strings.Builder
	sb.WriteString("---\n")
	sb.WriteString("name: " + yamlSafeQuote(name) + "\n")
	sb.WriteString("description: " + yamlSafeQuote(desc) + "\n")
	sb.WriteString(fmt.Sprintf("version: \"1.%d\"\n", maxInt(0, ed.Version-1)))
	sb.WriteString("kind: topic-editor\n")
	sb.WriteString("platform: " + firstStr(ed.Platform, "xiaohongshu") + "\n")
	sb.WriteString("---\n\n")
	sb.WriteString("# " + name + "\n\n")

	sb.WriteString("## 1. 账号定位与品味画像\n")
	if strings.TrimSpace(ed.Niche) != "" {
		sb.WriteString("- **领域与栏目**：" + strings.TrimSpace(ed.Niche) + "\n")
	}
	if strings.TrimSpace(ed.Audience) != "" {
		sb.WriteString("- **目标受众**：" + strings.TrimSpace(ed.Audience) + "\n")
	}
	if strings.TrimSpace(ed.TasteProfile) != "" {
		sb.WriteString("- **主编品味**：" + strings.TrimSpace(ed.TasteProfile) + "\n")
	}
	sb.WriteString("\n")

	if len(ed.Patterns) > 0 {
		sb.WriteString("## 2. 专属爆款母版与手绘配方\n")
		for i, pat := range ed.Patterns {
			sb.WriteString(fmt.Sprintf("%d. **%s**", i+1, firstStr(pat.Name, "爆款母版")))
			if pat.PreferredLayout != "" {
				sb.WriteString(fmt.Sprintf("（推荐图型 `%s`", pat.PreferredLayout))
				if pat.PageRange != "" {
					sb.WriteString(" · " + pat.PageRange)
				}
				sb.WriteString("）")
			}
			sb.WriteString("\n")
			if pat.Formula != "" {
				sb.WriteString("   - 公式：" + pat.Formula + "\n")
			}
			if pat.BestFor != "" {
				sb.WriteString("   - 适用目的：" + pat.BestFor + "\n")
			}
			if pat.ExampleTitle != "" {
				sb.WriteString("   - 标杆示例：《" + pat.ExampleTitle + "》\n")
			}
		}
		sb.WriteString("\n")
	}

	if len(ed.AntiPatterns) > 0 || len(ed.CustomRules) > 0 {
		sb.WriteString("## 3. 一票否决红线（Anti-Patterns）\n")
		for _, ap := range ed.AntiPatterns {
			if t := strings.TrimSpace(ap); t != "" {
				sb.WriteString("- ❌ " + t + "\n")
			}
		}
		for _, cr := range ed.CustomRules {
			if t := strings.TrimSpace(cr); t != "" {
				sb.WriteString("- 🔒 死命令：" + t + "\n")
			}
		}
		sb.WriteString("\n")
	}

	if len(ed.AnchorSamples) > 0 {
		sb.WriteString("## 4. 校准锚点（Few-Shot 标尺）\n")
		for _, an := range ed.AnchorSamples {
			tag := "👍 正例标尺"
			if !an.IsPositive {
				tag = "👎 反例红线"
			}
			sb.WriteString(fmt.Sprintf("- **%s**《%s》：%s\n", tag, firstNRunes(an.Title, 40), firstNRunes(an.Takeaway, 90)))
		}
		sb.WriteString("\n")
	}

	sb.WriteString("## 5. 执行协议（毒舌减法 + 80/20 探索）\n")
	sb.WriteString("- 禁止当老好人：严禁一次给出一堆“都不错”的选题制造决策瘫痪。\n")
	sb.WriteString("- 严格输出：1 个 🏆 唯一主推（80% 稳健命中历史高胜率母版）+ 最多 2 个按目的分流的备选（至少含 1 个 20% 跨界变异探索方向）+ 明确的 ❌ 淘汰排雷区。\n")
	sb.WriteString("- 用可证伪的手绘四维红绿灯体检（能不能画出来 / 3秒看不懂 / 划走后不后悔 / 是不是正确废话），拒绝虚无的 85 分 vs 88 分打分。\n")
	return sb.String()
}

func yamlSafeQuote(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func topicEditorSkillID(slug, fallbackID string) string {
	base := skills.SanitizeID(slug)
	if base == "" {
		base = skills.SanitizeID(fallbackID)
	}
	if base == "" {
		base = "default"
	}
	if strings.HasPrefix(base, "topic-editor-") {
		return base
	}
	return "topic-editor-" + base
}

var reTopicWord = regexp.MustCompile(`[a-zA-Z0-9]{2,}`)

// topicStopBigrams filters high-frequency Chinese function/filler 2-grams so
// asymmetric containment reflects topical overlap instead of boilerplate phrasing (#921).
var topicStopBigrams = map[string]bool{
	"一个": true, "一种": true, "一些": true, "一下": true, "一样": true, "一直": true,
	"的是": true, "的人": true, "的事": true, "时候": true, "怎么": true, "什么": true,
	"为什": true, "如何": true, "这样": true, "那样": true, "这个": true, "那个": true,
	"这些": true, "那些": true, "就是": true, "可以": true, "没有": true, "不是": true,
	"还是": true, "已经": true, "非常": true, "很多": true, "其实": true, "真的": true,
	"因为": true, "所以": true, "但是": true, "如果": true, "以及": true, "或者": true,
	"而且": true, "然后": true, "关于": true, "通过": true, "进行": true, "应该": true,
	"需要": true, "大家": true, "自己": true, "我们": true, "你们": true, "他们": true,
	"她们": true, "所有": true, "任何": true, "这里": true, "那里": true, "这么": true,
	"那么": true, "到底": true, "究竟": true, "千万": true, "一定": true,
}

// extractTopicBigrams extracts deterministic Chinese 2-grams and lowercase alphanumeric tokens
// with common stopword filtering for transparent negative-sample penalty and deduplication (#822, #921).
func extractTopicBigrams(text string) []string {
	text = strings.TrimSpace(strings.ToLower(text))
	if text == "" {
		return nil
	}
	const maxTokens = 512
	seenAll := map[string]bool{}
	var rawOut []string
	var filteredOut []string
	add := func(tok string) {
		if tok == "" || seenAll[tok] || len(rawOut) >= maxTokens {
			return
		}
		seenAll[tok] = true
		rawOut = append(rawOut, tok)
		if !topicStopBigrams[tok] {
			filteredOut = append(filteredOut, tok)
		}
	}
	// Alphanumeric tokens
	for _, w := range reTopicWord.FindAllString(text, 64) {
		add(w)
	}
	// Contiguous Han character runs -> 2-grams
	var hanBuf []rune
	flushHan := func() {
		if len(hanBuf) == 1 {
			add(string(hanBuf))
		} else if len(hanBuf) >= 2 {
			for i := 0; i < len(hanBuf)-1; i++ {
				add(string(hanBuf[i : i+2]))
				if len(rawOut) >= maxTokens {
					break
				}
			}
		}
		hanBuf = hanBuf[:0]
	}
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			hanBuf = append(hanBuf, r)
		} else if len(hanBuf) > 0 {
			flushHan()
		}
		if len(rawOut) >= maxTokens {
			break
		}
	}
	if len(hanBuf) > 0 && len(rawOut) < maxTokens {
		flushHan()
	}
	out := filteredOut
	if len(out) == 0 {
		out = rawOut
	}
	sort.Strings(out)
	return out
}

func bigramJaccard(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	setA := make(map[string]bool, len(a))
	for _, x := range a {
		setA[x] = true
	}
	inter := 0
	union := len(setA)
	seenB := map[string]bool{}
	for _, y := range b {
		if seenB[y] {
			continue
		}
		seenB[y] = true
		if setA[y] {
			inter++
		} else {
			union++
		}
	}
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// bigramContainment computes asymmetric overlap |A ∩ B| / min(|A|, |B|),
// so short rejected titles, anti-patterns, or recent titles match reliably
// against longer candidate titles or summaries (#921).
func bigramContainment(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	setA := make(map[string]bool, len(a))
	for _, x := range a {
		setA[x] = true
	}
	inter := 0
	seenB := make(map[string]bool, len(b))
	for _, y := range b {
		if seenB[y] {
			continue
		}
		seenB[y] = true
		if setA[y] {
			inter++
		}
	}
	minLen := len(setA)
	if len(seenB) < minLen {
		minLen = len(seenB)
	}
	if minLen == 0 {
		return 0
	}
	return float64(inter) / float64(minLen)
}

func splitAntiPatternClauses(ap string) []string {
	ap = strings.TrimSpace(ap)
	if ap == "" {
		return nil
	}
	parts := strings.FieldsFunc(ap, func(r rune) bool {
		switch r {
		case '、', '，', ',', '。', '；', ';', '（', '）', '(', ')', '/', '|', '\n', '\r', '：', ':', '“', '”', '「', '」':
			return true
		default:
			return false
		}
	})
	var out []string
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if len([]rune(p)) < 2 || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	if len(out) == 0 {
		out = []string{ap}
	}
	return out
}

func parseTopicPublishedTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02 15:04:05",
		"2006-01-02",
		"2006/01/02 15:04:05",
		"2006/01/02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func parseTopicTimeRangeCutoff(raw string, now time.Time) (time.Time, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "24h", "1d":
		return now.Add(-24 * time.Hour), true
	case "3d":
		return now.Add(-72 * time.Hour), true
	case "7d":
		return now.Add(-168 * time.Hour), true
	case "30d":
		return now.Add(-720 * time.Hour), true
	default:
		return time.Time{}, false
	}
}

func resolveCandidateTimestamp(primary string, fallbacks ...string) (time.Time, bool) {
	if ts, ok := parseTopicPublishedTime(primary); ok {
		return ts, true
	}
	for _, fb := range fallbacks {
		if ts, ok := parseTopicPublishedTime(fb); ok {
			return ts, true
		}
	}
	return time.Time{}, false
}

// rankTopicFilterCandidates performs transparent local pre-filtering (inspired by x-filter):
// FinalScore = PatternBonus + EngagementSignal - NegPenalty - DiversityPenalty.
func rankTopicFilterCandidates(
	ed *TopicEditorDoc,
	samples []TopicSampleDoc,
	candidates []TopicCandidateInput,
	recentTitles []string,
) (shortlisted []scoredTopicCandidate, autoDropped []TopicRejectedItem) {
	return rankTopicFilterCandidatesWithOpts(ed, samples, candidates, recentTitles, false)
}

func rankTopicFilterCandidatesWithOpts(
	ed *TopicEditorDoc,
	samples []TopicSampleDoc,
	candidates []TopicCandidateInput,
	recentTitles []string,
	preferComments bool,
) (shortlisted []scoredTopicCandidate, autoDropped []TopicRejectedItem) {
	if len(candidates) == 0 {
		return nil, nil
	}
	now := time.Now().UTC()

	// Build negative bigram pools (explicit negative samples + user-rejected topics + editor AntiPatterns).
	type negRef struct {
		label         string
		bigrams       []string
		exactPhrase   string
		isAntiPattern bool
	}
	var negPool []negRef
	for _, sm := range samples {
		if sm.IsPositive {
			continue
		}
		bg := extractTopicBigrams(sm.Title)
		if len(bg) == 0 {
			bg = sm.Gene.TopicBigrams
		}
		if len(bg) == 0 {
			bg = extractTopicBigrams(sm.Title + " " + sm.UserNote)
		}
		if len(bg) > 0 {
			negPool = append(negPool, negRef{label: firstNRunes(sm.Title, 24), bigrams: bg})
		}
	}
	if ed != nil {
		for _, rj := range ed.RejectedTopics {
			bg := extractTopicBigrams(rj.Title)
			if len(bg) == 0 {
				bg = rj.Bigrams
			}
			if len(bg) > 0 {
				negPool = append(negPool, negRef{label: firstStr(rj.Reason, firstNRunes(rj.Title, 20)), bigrams: bg})
			}
		}
		for _, ap := range ed.AntiPatterns {
			ap = strings.TrimSpace(ap)
			if ap == "" {
				continue
			}
			for _, clause := range splitAntiPatternClauses(ap) {
				clRunes := []rune(clause)
				clLower := strings.ToLower(clause)
				bg := extractTopicBigrams(clause)
				if len(bg) == 0 && len(clRunes) < 2 {
					continue
				}
				exact := ""
				if len(clRunes) >= 2 && len(clRunes) <= 10 {
					exact = clLower
				}
				negPool = append(negPool, negRef{
					label:         firstNRunes(clause, 24),
					bigrams:       bg,
					exactPhrase:   exact,
					isAntiPattern: true,
				})
			}
		}
	}

	// Build positive pattern tokens.
	type patRef struct {
		name    string
		weight  float64
		bigrams []string
	}
	var patPool []patRef
	if ed != nil {
		for _, p := range ed.Patterns {
			w := p.Weight
			if w <= 0 {
				w = 1.0
			}
			patPool = append(patPool, patRef{
				name:    p.Name,
				weight:  w,
				bigrams: extractTopicBigrams(p.Name + " " + p.Formula + " " + p.BestFor + " " + p.ExampleTitle),
			})
		}
	}
	var recentPool [][]string
	for _, rt := range recentTitles {
		if bg := extractTopicBigrams(rt); len(bg) > 0 {
			recentPool = append(recentPool, bg)
		}
	}

	var scored []scoredTopicCandidate
	for _, c := range candidates {
		title := strings.TrimSpace(c.Title)
		if title == "" {
			continue
		}
		titleLower := strings.ToLower(title)
		hayLower := strings.ToLower(title + " " + firstNRunes(c.Summary, 160))
		titleBg := extractTopicBigrams(title)
		fullBg := extractTopicBigrams(title + " " + firstNRunes(c.Summary, 160))

		// 1. Pattern affinity bonus (asymmetric containment against title+summary)
		bestPat := ""
		bestPatScore := 0.0
		for _, p := range patPool {
			sim := bigramContainment(fullBg, p.bigrams) * p.weight * 2.5
			if sim > bestPatScore {
				bestPatScore = sim
				bestPat = p.name
			}
		}

		// 2. Engagement & freshness signal (log-scaled, capped so metrics don't overwhelm editorial fit)
		// Curated community windvane items lack public Xiaohongshu/Douyin viral counters, so they use
		// an editorial baseline + relative forum signal instead of competing on raw likes (#935).
		eng := 0.0
		if strings.EqualFold(strings.TrimSpace(c.SourceType), "windvane") {
			eng += 2.2
			if strings.EqualFold(strings.TrimSpace(c.Rating), "hot") {
				eng += 0.5
			}
			for _, tg := range c.Tags {
				t := strings.TrimSpace(tg)
				if t == "#01" || t == "#02" || t == "#03" || t == "#04" || t == "#05" {
					eng += 0.25
					break
				}
			}
			if c.Views > 0 {
				eng += math.Min(0.45, math.Log10(float64(c.Views+1))*0.15)
			}
			if c.Comments > 0 {
				eng += math.Min(0.25, math.Log10(float64(c.Comments+1))*0.15)
			}
		} else {
			if c.Outlier >= 1.8 {
				eng += math.Min(1.5, (c.Outlier-1.0)*0.4)
			}
			if c.Collects > 0 {
				eng += math.Min(1.0, math.Log10(float64(c.Collects+1))*0.25)
			}
			if c.Likes > 0 {
				eng += math.Min(0.8, math.Log10(float64(c.Likes+1))*0.18)
			}
			if c.Growth24h > 0 {
				eng += math.Min(0.9, math.Log10(float64(c.Growth24h+1))*0.25)
			}
			commentMult := 1.0
			if preferComments {
				commentMult = 2.0
			}
			if c.Comments > 0 {
				eng += math.Min(0.6*commentMult, math.Log10(float64(c.Comments+1))*0.18*commentMult)
			}
			if len(c.TopComments) > 0 {
				if preferComments {
					eng += 0.65
				} else {
					eng += 0.25
				}
			}
			switch strings.ToLower(strings.TrimSpace(c.Rating)) {
			case "hot":
				eng += 0.8
			case "cold":
				eng -= 1.2
			}
		}
		if pubAt, ok := parseTopicPublishedTime(c.PublishedAt); ok {
			ageDays := now.Sub(pubAt).Hours() / 24.0
			switch {
			case ageDays <= 3:
				eng += 0.35
			case ageDays <= 7:
				eng += 0.25
			case ageDays <= 30:
				eng += 0.10
			case ageDays > 90:
				eng -= 0.15
			}
		}

		// 3. Negative-sample, rejected-topic & AntiPattern penalty (title-only asymmetric containment)
		maxNegSim := 0.0
		maxRejectSim := 0.0
		negLabel := ""
		negIsAnti := false
		for _, nr := range negPool {
			sim := 0.0
			if nr.isAntiPattern {
				if nr.exactPhrase != "" && strings.Contains(titleLower, nr.exactPhrase) {
					sim = 1.0
				} else if nr.exactPhrase != "" && strings.Contains(hayLower, nr.exactPhrase) {
					sim = 0.75
				} else if len(nr.bigrams) >= 2 {
					s := bigramContainment(titleBg, nr.bigrams)
					// Require meaningful overlap on longer anti-pattern clauses to prevent false positives.
					if s >= 0.45 {
						sim = s * 0.85
					}
				}
			} else {
				sim = bigramContainment(titleBg, nr.bigrams)
				if sim > maxRejectSim {
					maxRejectSim = sim
				}
			}
			if sim > maxNegSim {
				maxNegSim = sim
				negLabel = nr.label
				negIsAnti = nr.isAntiPattern
			}
		}
		negPenalty := maxNegSim * 5.0

		// 4. Recent topic similarity decay (title-only asymmetric containment)
		maxRecSim := 0.0
		for _, rbg := range recentPool {
			if sim := bigramContainment(titleBg, rbg); sim > maxRecSim {
				maxRecSim = sim
			}
		}
		dupPenalty := maxRecSim * 3.0

		finalScore := 1.0 + bestPatScore + eng - negPenalty - dupPenalty
		if maxRejectSim >= 0.42 || (negIsAnti && maxNegSim >= 0.65) {
			hitPrefix := "负样本惩罚："
			reasonFmt := "与你此前拒绝/标记反例的主题高度相似（相似度 %.0f%%），初筛直接淘汰"
			if negIsAnti {
				hitPrefix = "红线一票否决："
				reasonFmt = "直接命中主编避雷红线（匹配度 %.0f%%），初筛直接淘汰"
			}
			autoDropped = append(autoDropped, makeTopicRejectedFromCandidate(
				c,
				fmt.Sprintf(reasonFmt, maxNegSim*100),
				hitPrefix+negLabel,
				"infoGap",
			))
			continue
		}
		scored = append(scored, scoredTopicCandidate{
			Item:       c,
			Score:      finalScore,
			NegPenalty: negPenalty,
			DupPenalty: dupPenalty,
			PatternHit: bestPat,
		})
	}

	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].Score > scored[j].Score
	})

	// Cluster deduplication among candidates: keep diverse topics, then enforce fair multi-source
	// representation in the Top 12 shortlist so high-like public sources never starve curated sources (#935).
	var keptBigrams [][]string
	var deduped []scoredTopicCandidate
	for _, sc := range scored {
		bg := extractTopicBigrams(sc.Item.Title)
		isDup := false
		for _, kbg := range keptBigrams {
			if bigramContainment(bg, kbg) >= 0.60 || bigramJaccard(bg, kbg) >= 0.55 {
				isDup = true
				break
			}
		}
		if isDup {
			autoDropped = append(autoDropped, makeTopicRejectedFromCandidate(
				sc.Item,
				"与同批更高优候选高度同质，去重淘汰",
				"多样性聚类去重",
				"infoGap",
			))
			continue
		}
		deduped = append(deduped, sc)
		keptBigrams = append(keptBigrams, bg)
	}

	const maxShortlist = 12
	if len(deduped) <= maxShortlist {
		shortlisted = deduped
		return shortlisted, autoDropped
	}

	sourceBucket := func(src string) string {
		switch strings.ToLower(strings.TrimSpace(src)) {
		case "radar", "self":
			return "radar"
		case "vault":
			return "vault"
		case "windvane":
			return "windvane"
		case "archive":
			return "archive"
		case "article", "articles":
			return "article"
		case "works", "work":
			return "works"
		default:
			return "other"
		}
	}
	bucketIndices := map[string][]int{}
	var bucketOrder []string
	for idx, sc := range deduped {
		b := sourceBucket(sc.Item.SourceType)
		if _, exists := bucketIndices[b]; !exists {
			bucketOrder = append(bucketOrder, b)
		}
		bucketIndices[b] = append(bucketIndices[b], idx)
	}

	selectedIdx := make([]bool, len(deduped))
	if len(bucketOrder) > 1 {
		baseFloor := 2
		if len(bucketOrder) >= 6 {
			baseFloor = 1
		}
		for _, b := range bucketOrder {
			quota := baseFloor
			if b == "windvane" && len(bucketOrder) <= 4 {
				quota = 3
			}
			list := bucketIndices[b]
			for i := 0; i < len(list) && i < quota && len(shortlisted) < maxShortlist; i++ {
				idx := list[i]
				if !selectedIdx[idx] {
					selectedIdx[idx] = true
					shortlisted = append(shortlisted, deduped[idx])
				}
			}
		}
	}
	for idx, sc := range deduped {
		if selectedIdx[idx] {
			continue
		}
		if len(shortlisted) < maxShortlist {
			selectedIdx[idx] = true
			shortlisted = append(shortlisted, sc)
		} else if len(autoDropped) < 6 {
			autoDropped = append(autoDropped, makeTopicRejectedFromCandidate(
				sc.Item,
				"初筛匹配度偏低，未进入主编终审",
				"初筛减法淘汰",
				"",
			))
		}
	}
	sort.SliceStable(shortlisted, func(i, j int) bool {
		return shortlisted[i].Score > shortlisted[j].Score
	})
	return shortlisted, autoDropped
}
