package server

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	personaDocKind    = "persona"
	xhsBatchDocKind   = "xhs_batch"
	novelBibleDocKind = "novel_bible"
	assetKitDocKind   = "asset_kit"
	defaultAssetKitID = "kit_default"

	WorkflowKindXHSBatch   = "xhs_batch"
	WorkflowKindNovelPromo = "novel_promo"

	FormatStrategyHybridPromo       = "hybrid_promo"
	FormatStrategyComicStoryboard   = "comic_storyboard"
	FormatStrategySocialStoryCards  = "social_story_cards"
	FormatStrategyInfographicDecode = "infographic_decode"
	FormatStrategySingleLayout      = "single_layout"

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

type NovelCharacterLook struct {
	AssetReview
	ChapterKeys  []string          `json:"chapterKeys,omitempty"`
	ID           string            `json:"id"`                    // look_1, look_2...
	Label        string            `json:"label"`                 // 如 "十岁山村·粗布短褂" / "十四岁七玄门·青衫" / "夜行黑斗篷"
	StyleID      string            `json:"styleId,omitempty"`     // 空值跟随默认画风
	StylePinned  bool              `json:"stylePinned,omitempty"` // 显式选择，与旧版自动填充区分
	PeriodTag    string            `json:"periodTag,omitempty"`   // 适用时期或场景说明 (#331)
	Age          string            `json:"age,omitempty"`
	BaseAge      string            `json:"baseAge,omitempty"`
	Identity     string            `json:"identity,omitempty"`     // 该造型对应的身份/职业语境
	OutfitScene  string            `json:"outfitScene,omitempty"`  // 该造型的着装场景
	Appearance   string            `json:"appearance"`             // 该时期/造型完整静态外貌与服饰描述
	VoiceID      string            `json:"voiceId,omitempty"`      // 可选：该造型专属配音音色 ID（留空则共用角色主声线，#355）
	VoicePrompt  string            `json:"voicePrompt,omitempty"`  // 可选：该造型专属声线描述（如跨年龄段成长/变身，留空共用主声线，#355）
	AuditionLine string            `json:"auditionLine,omitempty"` // 可选：该造型专属试听台词 (#355)
	LockBaseRef  bool              `json:"lockBaseRef,omitempty"`  // 生成新造型定妆图时默认参考母版锁五官 (#331)
	IsBaseModel  bool              `json:"isBaseModel,omitempty"`  // 素模锁头基准造型：纯白极简打底衣裤，仅锁头部/骨相/体型，不参与章节出场 (#732)
	BaseRole     string            `json:"baseRole,omitempty"`     // "" | "master"（全龄基准正视图）| "age"（单龄素模四视图）(#747, #758)
	DeriveMode   string            `json:"deriveMode,omitempty"`   // lock_face | lock_outfit | age_shift | state_variant | independent (#681)
	SourceLookID string            `json:"sourceLookId,omitempty"` // 参考母版造型 ID，留空默认取首套主造型 (#681)
	RefSpecs     []generateItemRef `json:"refSpecs,omitempty"`     // 该造型专属定妆基准图
}

type NovelCharacter struct {
	AssetReview
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Aliases      []string             `json:"aliases,omitempty"`      // 别名/外号（如 ["二愣子"]），防同人异名重复建档 (#330)
	RoleTag      string               `json:"roleTag,omitempty"`      // 女主 | 男主 | 主角之父 | 反派 | 配角
	Scope        string               `json:"scope,omitempty"`        // core | arc | ephemeral (#330)
	VoiceID      string               `json:"voiceId,omitempty"`      // 绑定专属配音音色 Speaker ID（跨章继承，#340）
	VoicePrompt  string               `json:"voicePrompt,omitempty"`  // AI 设计或自定义的声线人设描述（Seed-Audio-1.5 广播剧音色锚点，#348）
	AuditionLine string               `json:"auditionLine,omitempty"` // 角色专属试听台词（#348）
	BaseFeatures string               `json:"baseFeatures,omitempty"` // 跨时期恒定骨相五官与辨识印记 (#331)
	ActiveLookID string               `json:"activeLookId,omitempty"` // 本章默认激活造型 ID (#331)
	Looks        []NovelCharacterLook `json:"looks,omitempty"`        // 多时期/多场景造型变体列表 (#331)
	Appearance   string               `json:"appearance"`             // 兼容层：自动镜像当前激活造型外貌描述
	Wardrobe     string               `json:"wardrobe,omitempty"`     // 兼容层补充
	ChapterKeys  []string             `json:"chapterKeys,omitempty"`  // 出场章节 Key 列表（用于按章筛选浏览 #682）
	RefSpecs     []generateItemRef    `json:"refSpecs,omitempty"`     // 兼容层：自动镜像当前激活造型定妆图
}

// ActiveLook returns the active NovelCharacterLook for this chapter (or Looks[0] if unset).
func (ch NovelCharacter) ActiveLook() *NovelCharacterLook {
	if len(ch.Looks) == 0 {
		return nil
	}
	want := strings.TrimSpace(ch.ActiveLookID)
	if want != "" {
		for i := range ch.Looks {
			if strings.EqualFold(ch.Looks[i].ID, want) || strings.EqualFold(ch.Looks[i].Label, want) {
				cp := ch.Looks[i]
				return &cp
			}
		}
	}
	cp := ch.Looks[0]
	return &cp
}

// EffectiveVoicePrompt returns the active look's custom voicePrompt if set, falling back to
// the character's shared main voicePrompt (#355).
func (ch NovelCharacter) EffectiveVoicePrompt() string {
	if lk := ch.ActiveLook(); lk != nil && strings.TrimSpace(lk.VoicePrompt) != "" {
		return strings.TrimSpace(lk.VoicePrompt)
	}
	return strings.TrimSpace(ch.VoicePrompt)
}

// EffectiveVoiceID returns the active look's custom voiceId if set, falling back to
// the character's shared main voiceId (#355).
func (ch NovelCharacter) EffectiveVoiceID() string {
	if lk := ch.ActiveLook(); lk != nil && strings.TrimSpace(lk.VoiceID) != "" {
		return strings.TrimSpace(lk.VoiceID)
	}
	return strings.TrimSpace(ch.VoiceID)
}

// EffectiveAuditionLine returns the active look's audition line if set, falling back to
// the character's main audition line (#355).
func (ch NovelCharacter) EffectiveAuditionLine() string {
	if lk := ch.ActiveLook(); lk != nil && strings.TrimSpace(lk.AuditionLine) != "" {
		return strings.TrimSpace(lk.AuditionLine)
	}
	return strings.TrimSpace(ch.AuditionLine)
}

type NovelProp struct {
	AssetReview
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Aliases           []string          `json:"aliases,omitempty"`           // 别名/未揭晓前称谓（如 ["墨大夫的旧书"]，防跨章真名揭晓时重复建档 #382）
	Inscription       string            `json:"inscription,omitempty"`       // 器物/书册表面真实题字或铭文（留空则强制无字封面，防指代标签印上画面 #382）
	RevealedAtSegment *int              `json:"revealedAtSegment,omitempty"` // 首次揭晓真名的 0-based 章节索引（前文分镜文案防剧透 #382）
	Scope             string            `json:"scope,omitempty"`             // core | arc | ephemeral (#330)
	Description       string            `json:"description"`                 // 锁定材质/颜色/造型纹样锚点
	StyleID           string            `json:"styleId,omitempty"`           // 可选：该道具定妆图对应的画风编号 (#649)
	ChapterKeys       []string          `json:"chapterKeys,omitempty"`       // 出场章节 Key 列表 (#682)
	RefSpecs          []generateItemRef `json:"refSpecs,omitempty"`          // 道具设定图
}

type NovelSceneVariant struct {
	ID          string            `json:"id"`                 // var_1, var_2...
	Label       string            `json:"label"`              // 如 "白昼常态" / "深夜油灯" / "雨夜战损"
	StyleID     string            `json:"styleId,omitempty"`  // 可选：该场景变体对应的画风编号 (#649)
	Description string            `json:"description"`        // 该状态下的光照/天气/陈设描述
	RefSpecs    []generateItemRef `json:"refSpecs,omitempty"` // 该状态专属空镜参考图
}

type NovelScene struct {
	AssetReview
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Scope           string              `json:"scope,omitempty"`           // core | arc | ephemeral (#330)
	ActiveVariantID string              `json:"activeVariantId,omitempty"` // 本章默认激活状态变体 (#331)
	Variants        []NovelSceneVariant `json:"variants,omitempty"`        // 常驻主场景可选时段/状态子变体 (#331)
	Description     string              `json:"description"`               // 锁定时代建筑/陈设/光影色调锚点
	ChapterKeys     []string            `json:"chapterKeys,omitempty"`     // 出场章节 Key 列表 (#682)
	RefSpecs        []generateItemRef   `json:"refSpecs,omitempty"`        // 无人空镜概念图
}

// ChapterLookDirective captures an approved per-chapter costume/look directive for a character (#373):
// which Look is active in this chapter, any mid-chapter switch point + target Look, and temporary
// micro-state delta notes (e.g. wet hair, mud on sleeves) that do not require a separate turnaround sheet.
type ChapterLookDirective struct {
	CharacterID    string `json:"characterId,omitempty"`
	CharacterName  string `json:"characterName"`
	LookID         string `json:"lookId,omitempty"`
	LookLabel      string `json:"lookLabel,omitempty"`
	SwitchToLookID string `json:"switchToLookId,omitempty"`
	SwitchTrigger  string `json:"switchTrigger,omitempty"`
	DeltaNote      string `json:"deltaNote,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// ChapterContinuityState stores an end-of-chapter continuity snapshot (location, time, active looks,
// temporary damage/props) used as a read-only anchor when planning the next batch of chapters (#373).
type ChapterContinuityState struct {
	Location       string            `json:"location,omitempty"`
	TimeNote       string            `json:"timeNote,omitempty"`
	Summary        string            `json:"summary,omitempty"`
	CharacterLooks map[string]string `json:"characterLooks,omitempty"`
	CharacterState map[string]string `json:"characterState,omitempty"`
	KeyProps       []string          `json:"keyProps,omitempty"`
}

type NovelBible struct {
	ID                   string                 `json:"id,omitempty"`
	ProjectID            string                 `json:"projectId,omitempty"` // linked NovelProject ID (#329)
	Title                string                 `json:"title"`
	Genre                string                 `json:"genre,omitempty"`
	EraSpec              string                 `json:"eraSpec,omitempty"` // 具体朝代/年代器物服制锚点 (#329)
	WorldSummary         string                 `json:"worldSummary,omitempty"`
	Style                string                 `json:"style,omitempty"`                // canonical unified art style owned by Novel Bible (#325)
	NarrativePOV         string                 `json:"narrativePov,omitempty"`         // first_person | third_person | dialogue
	NarratorMode         string                 `json:"narratorMode,omitempty"`         // custom | character (bind narrator voice to a character, e.g. 第一人称韩立, #349)
	NarratorCharacterID  string                 `json:"narratorCharacterId,omitempty"`  // bound character ID when narratorMode == "character" (#349)
	NarratorVoiceID      string                 `json:"narratorVoiceId,omitempty"`      // independent narrator Seed-TTS-2.0 fallback ID (#349)
	NarratorVoicePrompt  string                 `json:"narratorVoicePrompt,omitempty"`  // independent narrator Seed-Audio-1.5 natural-language voice prompt (#349)
	NarratorAuditionLine string                 `json:"narratorAuditionLine,omitempty"` // narrator audition line (#349)
	ShotLookNotes        []string               `json:"shotLookNotes,omitempty"`        // scene and line choices from the manuscript reader
	LookDirectives       []ChapterLookDirective `json:"lookDirectives,omitempty"`       // per-chapter approved look directives & mid-chapter switches (#373)
	Characters           []NovelCharacter       `json:"characters"`
	Props                []NovelProp            `json:"props"`
	Scenes               []NovelScene           `json:"scenes"`
	Builtin              bool                   `json:"builtin,omitempty"`
}

type SlideOnScreenDialogue struct {
	CharacterID   string `json:"characterId,omitempty"`
	CharacterName string `json:"characterName,omitempty"`
	Line          string `json:"line"`
}

type BatchSlidePlan struct {
	Locked              bool                    `json:"locked,omitempty"`              // reviewer locked this slide against partial replan / batch patch (#835)
	ThemeEdited         bool                    `json:"themeEdited,omitempty"`         // reviewer's per-slide text takes precedence over the manuscript
	PromptOverride      string                  `json:"promptOverride,omitempty"`      // user-edited composition, independent of the script and theme
	SkipAutoSceneAnchor bool                    `json:"skipAutoSceneAnchor,omitempty"` // user took over scene text inline (#828)
	SkipAutoAnchor      bool                    `json:"skipAutoAnchor,omitempty"`      // user took over full anchor block inline (#828)
	Index             int                     `json:"index"`
	Role              string                  `json:"role,omitempty"`       // cover | body | summary | cliffhanger
	VisualKind        string                  `json:"visualKind,omitempty"` // cover | world_map | comic_panel | quote_card | clue_infographic | cliffhanger (#310)
	Title             string                  `json:"title,omitempty"`
	Theme             string                  `json:"theme"`
	Text              string                  `json:"text,omitempty"` // legacy only; unified into Theme (#307)
	Layout            string                  `json:"layout,omitempty"`
	CharacterIDs      []string                `json:"characterIds,omitempty"`      // on-stage characters (#310)
	CharacterLooks    map[string]string       `json:"characterLooks,omitempty"`    // per-slide outfit/period override: charId -> lookId (#331)
	PropIDs           []string                `json:"propIds,omitempty"`           // on-stage key props (#310)
	SceneID           string                  `json:"sceneId,omitempty"`           // active scene (#310)
	SceneVariantID    string                  `json:"sceneVariantId,omitempty"`    // optional per-slide scene state variant (#331)
	ComicNarration    *bool                   `json:"comicNarration,omitempty"`    // 漫画分镜讲解/旁白文字开关（小说漫剧默认关闭 #367）
	ComicBubble       *bool                   `json:"comicBubble,omitempty"`       // 漫画分镜对白气泡/音效拟声词/重点词开关（默认开启 #367）
	OnScreenDialogues []SlideOnScreenDialogue `json:"onScreenDialogues,omitempty"` // 画面中出现的角色对白气泡原文（视频强制配音对齐 #367）
	OnScreenSFX       []string                `json:"onScreenSfx,omitempty"`       // 画面中出现的音效拟声词（视频强制音效对齐 #367）
	OnScreenKeywords  []string                `json:"onScreenKeywords,omitempty"`  // 画面中出现的2~4字重点冲击词 (#367)
	UseRef            *bool                   `json:"useRef,omitempty"`
	RefReason         string                  `json:"refReason,omitempty"`
	ImageID           string                  `json:"imageId,omitempty"`    // pinned generated image ID (#307)
	ImageRunID        string                  `json:"imageRunId,omitempty"` // run ID owning ImageID (#307)
}

// resolveSlideComicFlags resolves the comic-storyboard narration & speech-bubble/SFX
// switches for a storyboard slide. Both narration and dialogue bubbles default to TRUE
// across comic/novel_promo and XHS workflows unless explicitly set to false (#980).
func resolveSlideComicFlags(b *XHSBatchDoc, sl BatchSlidePlan) (narration, bubble bool) {
	narration = true
	bubble = true
	if b != nil {
		if b.VisualConfig.ComicNarration != nil {
			narration = *b.VisualConfig.ComicNarration
		}
		if b.VisualConfig.ComicBubble != nil {
			bubble = *b.VisualConfig.ComicBubble
		}
	}
	if sl.ComicNarration != nil {
		narration = *sl.ComicNarration
	}
	if sl.ComicBubble != nil {
		bubble = *sl.ComicBubble
	}
	return narration, bubble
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
	theme := trimOuterBlankLines(sl.Theme)
	text := trimOuterBlankLines(sl.Text)
	if theme == "" {
		return text
	}
	if text == "" || strings.Contains(theme, text) {
		return theme
	}
	return theme + "\n" + text
}

// effectiveSlideTheme produces the clean display/copywriting Theme field so
// cover slides explicitly identify themselves as 小红书封面图 (#307).
func effectiveSlideTheme(sl BatchSlidePlan, idx int) string {
	return effectiveSlideThemeForWorkflow(sl, idx, WorkflowKindXHSBatch)
}

func effectiveSlideThemeForWorkflow(sl BatchSlidePlan, idx int, workflowKind string) string {
	base := slideUnifiedTheme(sl)
	if base == "" {
		return ""
	}
	if isCoverSlide(sl, idx) {
		if NormalizeWorkflowKind(workflowKind) == WorkflowKindNovelPromo {
			if sl.VisualKind == "comic_panel" || strings.HasPrefix(sl.Layout, "SB-") {
				return base
			}
			if !strings.Contains(base, "封面") {
				return "小说推文悬念封面：" + base
			}
			return base
		}
		if !strings.Contains(base, "小红书封面") {
			return "小红书封面图：" + base
		}
	}
	return base
}

const xhsHiddenCardContextMarker = "背景上下文，仅供生图理解"

// effectiveSlideThemeForGeneration builds the Theme passed into image
// generation (prompt.Build / site server-side prompt composition).
// Cover slides keep their 小红书封面图 prefix (#307). Because subsequent cards
// are generated statelessly, non-cover Xiaohongshu slides append a clearly
// fenced hidden-context note specifying (1) this slide's Xiaohongshu card role
// and position, and (2) the overarching post topic, while explicitly forbidding
// the image model from rendering those meta-annotations onto the image (#315).
func effectiveSlideThemeForGeneration(sl BatchSlidePlan, idx, totalSlides int, topic, workflowKind string) string {
	base := effectiveSlideThemeForWorkflow(sl, idx, workflowKind)
	if base == "" {
		return ""
	}
	if isCoverSlide(sl, idx) || NormalizeWorkflowKind(workflowKind) != WorkflowKindXHSBatch {
		return base
	}
	if strings.Contains(base, xhsHiddenCardContextMarker) {
		return base
	}
	pageNum := idx + 1
	if pageNum < 2 {
		pageNum = 2
	}
	roleLabel := "内页卡片"
	if strings.EqualFold(strings.TrimSpace(sl.Role), "summary") {
		roleLabel = "结尾总结卡片"
	}
	cardPos := fmt.Sprintf("小红书图文笔记的第 %d 张%s", pageNum, roleLabel)
	if totalSlides > 0 {
		cardPos = fmt.Sprintf("小红书图文笔记的第 %d/%d 张%s", pageNum, totalSlides, roleLabel)
	}
	topicClause := ""
	if cleanTopic := strings.TrimSpace(topic); cleanTopic != "" {
		topicClause = "，所属整篇主题是：" + cleanTopic
	}
	return fmt.Sprintf(
		"%s\n（%s，严禁将括号内任何文字绘制或显示在图片上：本图是%s%s。请结合该总主题的领域场景与小红书卡片视觉节奏构图，图上文字仅呈现上方本页内容，切勿将平台名、页码卡片身份、总主题标注或本段说明画进图片。）",
		base, xhsHiddenCardContextMarker, cardPos, topicClause,
	)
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
	ID               string           `json:"id"`
	Index            int              `json:"index"`
	Topic            string           `json:"topic"`
	SourceLabel      string           `json:"sourceLabel,omitempty"` // chapter/slice label for multi-chapter serialization (#328)
	Angle            string           `json:"angle,omitempty"`
	OpeningHook      string           `json:"openingHook,omitempty"`   // concrete first-screen opening hook (#323)
	SourceExcerpt    string           `json:"sourceExcerpt,omitempty"` // episode plot excerpt from original novel (#310)
	Payoff           string           `json:"payoff,omitempty"`        // tangible episode stage payoff ("先喂肉") (#323)
	Cliffhanger      string           `json:"cliffhanger,omitempty"`   // episode cliffhanger hook (#310)
	Suspense         string           `json:"suspense,omitempty"`      // longer-running unresolved thread (#323)
	ImageCount       int              `json:"imageCount"`
	ImageCountAuto   bool             `json:"imageCountAuto"`
	StyleOverride    string           `json:"styleOverride,omitempty"`
	ResolvedStyle    string           `json:"resolvedStyle,omitempty"`
	StyleReason      string           `json:"styleReason,omitempty"`
	Enabled          bool             `json:"enabled"`
	Status           string           `json:"status"` // pending | planning | plan_ready | generating | copywriting | assembling | done | partial | failed | copy_failed | skipped
	PlanApproved     bool             `json:"planApproved,omitempty"`
	PlanSlides       []BatchSlidePlan `json:"planSlides,omitempty"`
	RunID            string           `json:"runId,omitempty"`
	CopyResult       *BatchCopyResult `json:"copyResult,omitempty"`
	PostID           string           `json:"postId,omitempty"`
	VideoPath        string           `json:"videoPath,omitempty"`        // 已合成漫剧成片 MP4 本地路径 (#340)
	SubtitlePath     string           `json:"subtitlePath,omitempty"`     // 配套 SRT 字幕路径 (#340)
	VideoDurationSec float64          `json:"videoDurationSec,omitempty"` // 成片时长（秒） (#340)
	VideoStatus      string           `json:"videoStatus,omitempty"`      // "" | "planning" | "tts" | "rendering" | "done" | "failed" (#340)
	VideoError       string           `json:"videoError,omitempty"`       // 视频合成失败原因 (#340)
	AutoAppended     bool           `json:"autoAppended,omitempty"`     // appended automatically by novel autopilot slicing (#336)
	Error            string         `json:"error,omitempty"`
	ErrorCode        string         `json:"errorCode,omitempty"`
	ErrorExtra       map[string]any `json:"errorExtra,omitempty"`
	Attempts         int            `json:"attempts,omitempty"`
}

type BatchVisualConfig struct {
	ModelRef          string            `json:"modelRef"`
	Resolution        string            `json:"resolution"`
	Quality           string            `json:"quality,omitempty"`
	Style1            string            `json:"style1,omitempty"`
	Style2            string            `json:"style2,omitempty"`
	Layout            string            `json:"layout,omitempty"`
	Ratio             string            `json:"ratio,omitempty"`
	Color             string            `json:"color,omitempty"`
	Tone              string            `json:"tone,omitempty"`
	Mood              string            `json:"mood,omitempty"`
	Mode              string            `json:"mode,omitempty"`
	Whitespace        string            `json:"whitespace,omitempty"`
	ComicGraphicText  bool              `json:"comicGraphicText,omitempty"`
	ComicNarration    *bool             `json:"comicNarration,omitempty"`    // 漫画分镜旁白全局默认开关 (#335)
	ComicBubble       *bool             `json:"comicBubble,omitempty"`       // 漫画分镜气泡文字全局默认开关 (#335)
	CoverVisualAnchor *bool             `json:"coverVisualAnchor,omitempty"` // Deprecated: ignored since #983; kept for backward-compatible JSON deserialization of legacy saved batches.
	IPRefMode         string            `json:"ipRefMode,omitempty"`         // auto | cover_summary | all | none
	Refs              []string          `json:"refs,omitempty"`
	RefSpecs          []generateItemRef `json:"refSpecs,omitempty"`
}

type BatchCopyConfig struct {
	Platform    string   `json:"platform"`
	Tone        string   `json:"tone"`
	Requirement string   `json:"requirement,omitempty"`
	ModelRef    string   `json:"modelRef,omitempty"`
	SkillIDs    []string `json:"skillIds,omitempty"`
}

type NovelAutopilotConfig struct {
	Enabled               bool   `json:"enabled"`                     // 是否在分集列表耗尽时自动从小说书源往后切段续做 (#336)
	BookID                string `json:"bookId,omitempty"`            // 关联的长篇小说书源 ID
	ProjectID             string `json:"projectId,omitempty"`         // 关联的连载小说项目 ID
	UseSegmentQueue       bool   `json:"useSegmentQueue,omitempty"`   // 按精准章节索引队列逐章全自动制作 (#362)
	SegmentQueue          []int  `json:"segmentQueue,omitempty"`      // 待制作的章节索引队列（0-based） (#362)
	CompletedSegments     []int  `json:"completedSegments,omitempty"` // 本轮已拆解入列的章节索引 (#362)
	NextStartRune         int    `json:"nextStartRune"`               // 下一段起始字数游标
	WindowRunes           int    `json:"windowRunes,omitempty"`       // 单次自动切段跨度（默认 12000 字）
	SplitMode             string `json:"splitMode,omitempty"`         // episodes | single
	EpisodeCount          int    `json:"episodeCount,omitempty"`      // 0 = AI 自动推荐集数
	EpisodeCountAuto      bool   `json:"episodeCountAuto,omitempty"`
	DefaultImageCount     int    `json:"defaultImageCount,omitempty"`
	ImageCountAuto        bool   `json:"imageCountAuto,omitempty"`
	NarrativePOV          string `json:"narrativePov,omitempty"` // first_person | third_person | dialogue
	AdaptStyle            string `json:"adaptStyle,omitempty"`   // viral_hook | faithful_immersive
	Direction             string `json:"direction,omitempty"`
	AnalyzeModelRef       string `json:"analyzeModelRef,omitempty"`       // 小说拆解文字模型
	AutoCoreCharacterRefs bool   `json:"autoCoreCharacterRefs,omitempty"` // 新出场核心角色自动先补定妆基准图（默认 false）
	AutoDesignVoices      bool   `json:"autoDesignVoices,omitempty"`      // 新出场角色自动匹配专属声线（不覆盖已有声线） (#362)
	AssetImageModelRef    string `json:"assetImageModelRef,omitempty"`    // 新核心角色补定妆图生图模型（空则跟随导演台生图模型）
	AssetResolution       string `json:"assetResolution,omitempty"`       // 定妆图分辨率（默认 1k）
	BookExhausted         bool   `json:"bookExhausted,omitempty"`
	LastSliceStartRune    int    `json:"lastSliceStartRune,omitempty"`
	LastSliceEndRune      int    `json:"lastSliceEndRune,omitempty"`
	LastSliceLabel        string `json:"lastSliceLabel,omitempty"`
}

// StoryboardStrategy captures user-controlled storyboard planning parameters
// shared across beginner presets and the advanced collapsible strategy drawer (#835).
type StoryboardStrategy struct {
	PresetID         string `json:"presetId,omitempty"`         // standard | fast_hook | cinematic | pure_comic | custom
	TargetImageCount int    `json:"targetImageCount,omitempty"` // 0 = follow episode/auto; 1..20 = override
	TextDensity      string `json:"textDensity,omitempty"`      // "" | none | minimal | full
	ShotBias         string `json:"shotBias,omitempty"`         // "" | balanced | closeup | wide
	Direction        string `json:"direction,omitempty"`        // one-line director intent used on initial batch start (#835)
	GlobalPromptRule string `json:"globalPromptRule,omitempty"` // global visual/lighting/atmosphere directive injected into every slide
	AvoidRule        string `json:"avoidRule,omitempty"`        // global forbidden/negative rules
	CustomSystemHint string `json:"customSystemHint,omitempty"` // optional advanced director rule appended before JSON guardrails
}

func NormalizeStoryboardStrategy(in *StoryboardStrategy) *StoryboardStrategy {
	if in == nil {
		return nil
	}
	out := &StoryboardStrategy{
		PresetID:         strings.TrimSpace(in.PresetID),
		TargetImageCount: in.TargetImageCount,
		Direction:        strings.TrimSpace(in.Direction),
		GlobalPromptRule: strings.TrimSpace(in.GlobalPromptRule),
		AvoidRule:        strings.TrimSpace(in.AvoidRule),
		CustomSystemHint: strings.TrimSpace(in.CustomSystemHint),
	}
	if out.TargetImageCount < 0 {
		out.TargetImageCount = 0
	} else if out.TargetImageCount > 20 {
		out.TargetImageCount = 20
	}
	switch strings.ToLower(strings.TrimSpace(in.TextDensity)) {
	case "none", "minimal", "full":
		out.TextDensity = strings.ToLower(strings.TrimSpace(in.TextDensity))
	}
	switch strings.ToLower(strings.TrimSpace(in.ShotBias)) {
	case "balanced", "closeup", "wide":
		out.ShotBias = strings.ToLower(strings.TrimSpace(in.ShotBias))
	}
	if out.PresetID == "" && out.TargetImageCount == 0 && out.TextDensity == "" && out.ShotBias == "" &&
		out.Direction == "" && out.GlobalPromptRule == "" && out.AvoidRule == "" && out.CustomSystemHint == "" {
		return nil
	}
	return out
}

// buildStoryboardStrategyPromptBlock converts structured StoryboardStrategy rules
// into concise, high-priority director instructions for the planning LLM (#835).
func buildStoryboardStrategyPromptBlock(st *StoryboardStrategy) string {
	norm := NormalizeStoryboardStrategy(st)
	if norm == nil {
		return ""
	}
	var lines []string
	switch norm.TextDensity {
	case "none":
		lines = append(lines, "- **画面文字密度（纯画面无字）**：严禁在画面中安排对话气泡、旁白文字框或大字标题，全部通过纯视觉动作、表情与构图讲故事（onScreenDialogues 留空）。")
	case "minimal":
		lines = append(lines, "- **画面文字密度（精简气泡）**：以视觉画面为主导，单页最多 1 句高冲击短台词气泡（≤ 12 字）或 1 个音效拟声词，严禁堆砌长段解说文字。")
	case "full":
		lines = append(lines, "- **画面文字密度（完整对白+旁白）**：允许在画面合理留白处安排清晰的对白气泡与简短叙事旁白，完整传达关键台词与内心独白。")
	}
	switch norm.ShotBias {
	case "closeup":
		lines = append(lines, "- **镜头景别倾向（多特写重情绪）**：高潮与心理转折页优先安排面部近景/大特写、眼神光影与手部微动作细节，强化情绪张力。")
	case "wide":
		lines = append(lines, "- **镜头景别倾向（多全景重氛围）**：多安排环境全景、空间纵深与光影构图，让角色置身于有故事感的场景氛围中，留足电影感呼吸空间。")
	case "balanced":
		lines = append(lines, "- **镜头景别倾向（景别均衡）**：远景建置环境、中景推进互动、近景特写放大情绪高点，相邻镜头景别交替变化。")
	}
	if norm.Direction != "" {
		lines = append(lines, "- **本次导演意图**："+norm.Direction)
	}
	if norm.GlobalPromptRule != "" {
		lines = append(lines, "- **全局视觉/光影/叙事统一定调（每镜必须贯彻）**："+norm.GlobalPromptRule)
	}
	if norm.AvoidRule != "" {
		lines = append(lines, "- **全局避坑与禁止项（严格回避）**："+norm.AvoidRule)
	}
	if norm.CustomSystemHint != "" {
		lines = append(lines, "- **导演附加分镜规则**："+norm.CustomSystemHint)
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n【用户自定义分镜策略（高优先级，在不破坏 JSON 格式与单镜自包含铁律的前提下严格执行）】\n" + strings.Join(lines, "\n") + "\n"
}

type XHSBatchDoc struct {
	ID                   string                `json:"id"`
	Title                string                `json:"title"`
	WorkflowKind         string                `json:"workflowKind,omitempty"`   // xhs_batch (default) | novel_promo (#310)
	FormatStrategy       string                `json:"formatStrategy,omitempty"` // hybrid_promo | comic_storyboard | social_story_cards | infographic_decode | single_layout | custom (#310, #830)
	CustomLayoutStrategy *CustomLayoutStrategy `json:"customLayoutStrategy,omitempty"` // user-defined pool/slots/sequence layout choreography (#830)
	StoryboardStrategy   *StoryboardStrategy   `json:"storyboardStrategy,omitempty"`   // user progressive storyboard controls (#835)
	NovelBible        *NovelBible           `json:"novelBible,omitempty"`     // world consistency bible (#310)
	CanvasID          string                `json:"canvasId,omitempty"`
	NodeID            string                `json:"nodeId,omitempty"`
	Persona           PersonaProfile        `json:"persona"`
	GateMode          string                `json:"gateMode"`      // canary | plan_first | auto
	StyleStrategy     string                `json:"styleStrategy"` // single | pool_round_robin | pool_ai | ai_auto
	StylePool         []string              `json:"stylePool,omitempty"`
	OnError           string                `json:"onError"` // pause | skip
	Status            string                `json:"status"`  // idle | running | paused | paused_canary | paused_plan_review | paused_error | paused_recovered | completed | canceled
	PauseReason       string                `json:"pauseReason,omitempty"`
	PauseErrorCode    string                `json:"pauseErrorCode,omitempty"`
	PauseErrorExtra   map[string]any        `json:"pauseErrorExtra,omitempty"`
	LastErrorCode     string                `json:"lastErrorCode,omitempty"`
	LastErrorExtra    map[string]any        `json:"lastErrorExtra,omitempty"`
	CanaryApproved    bool                  `json:"canaryApproved,omitempty"`
	PlanApproved      bool                  `json:"planApproved,omitempty"`
	RunQuotaTarget    int                   `json:"runQuotaTarget,omitempty"`    // 定额连跑目标篇数 (#336)
	RunQuotaRemaining int                   `json:"runQuotaRemaining,omitempty"` // 剩余定额篇数（>0 时全自动连跑并在归零时自动暂停） (#336)
	RunQuotaCompleted int                   `json:"runQuotaCompleted,omitempty"` // 本轮定额已完成篇数 (#336)
	AutopilotStage    string                `json:"autopilotStage,omitempty"`    // 实时自动切段/补定妆阶段提示 (#336)
	NovelAutopilot    *NovelAutopilotConfig `json:"novelAutopilot,omitempty"`    // 小说书源自动往后切段配置 (#336)
	AutoRenderVideo   bool                  `json:"autoRenderVideo,omitempty"`   // 连做或出图完成后自动合成漫剧视频 (#340)
	VideoConfig       *NovelVideoConfig     `json:"videoConfig,omitempty"`       // 漫剧视频合成默认配置 (#340)
	CurrentIndex      int                   `json:"currentIndex"`
	VisualConfig      BatchVisualConfig     `json:"visualConfig"`
	CopyConfig        BatchCopyConfig       `json:"copyConfig"`
	PlanSkillIDs      []string              `json:"planSkillIds,omitempty"`
	Items             []BatchTopicItem      `json:"items"`
	TopicFilePath     string                `json:"topicFilePath,omitempty"`
	CreatedAt         string                `json:"createdAt,omitempty"`
	UpdatedAt         string                `json:"updatedAt,omitempty"`
}

// EffectiveCoverVisualAnchor is deprecated and always returns false (#983).
// Two-phase P1 cover-anchored generation has been removed in favor of single-phase
// full-parallel slide generation with text-level SeriesOutline consistency.
func (b *XHSBatchDoc) EffectiveCoverVisualAnchor() bool {
	return false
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

func NormalizeWorkflowKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case WorkflowKindNovelPromo, "novel", "comic_promo":
		return WorkflowKindNovelPromo
	default:
		return WorkflowKindXHSBatch
	}
}

func NormalizeFormatStrategy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case FormatStrategyComicStoryboard, "comic", "storyboard":
		return FormatStrategyComicStoryboard
	case FormatStrategySocialStoryCards, "social", "social_card", "cards":
		return FormatStrategySocialStoryCards
	case FormatStrategyInfographicDecode, "infographic", "decode":
		return FormatStrategyInfographicDecode
	case FormatStrategySingleLayout, "single", "locked":
		return FormatStrategySingleLayout
	case FormatStrategyCustom:
		return FormatStrategyCustom
	default:
		return FormatStrategyHybridPromo
	}
}

func NormalizeNovelPOV(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "third_person", "third", "第三人称":
		return "third_person"
	case "dialogue", "original_dialogue", "对话", "原著对话":
		return "dialogue"
	default:
		return "first_person"
	}
}

func NormalizeNovelAdaptStyle(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "faithful_immersive", "faithful", "immersive", "原著", "忠实原著":
		return "faithful_immersive"
	default:
		return "viral_hook"
	}
}

func cleanStringList(in []string, max int) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		k := strings.ToLower(v)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, v)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

func cleanAssetRefSpecs(specs []generateItemRef, role, fallbackNote, label string) []generateItemRef {
	if len(specs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []generateItemRef
	for _, sp := range specs {
		p := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath))
		if p == "" {
			continue
		}
		k := strings.ToLower(p)
		if seen[k] {
			continue
		}
		seen[k] = true
		sp.Path = p
		sp.LocalPath = ""
		sp.Role = firstStr(strings.TrimSpace(sp.Role), role)
		sp.Label = firstStr(strings.TrimSpace(sp.Label), label)
		sp.Note = firstStr(strings.TrimSpace(sp.Note), fallbackNote)
		out = append(out, sp)
		if len(out) >= 3 {
			break
		}
	}
	return out
}

func NormalizeNovelAssetScope(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "core", "常驻", "核心":
		return "core"
	case "ephemeral", "transient", "once", "过场", "临时", "单章", "龙套", "路人", "龙套角色", "配角龙套":
		return "ephemeral"
	case "arc", "阶段", "篇章":
		return "arc"
	default:
		if fallback != "" {
			return fallback
		}
		return "arc"
	}
}

func defaultCharacterScopeFromRoleTag(roleTag string) string {
	rt := strings.TrimSpace(roleTag)
	for _, kw := range []string{"主角", "男主", "女主", "第一人称", "叙述者", "主人公"} {
		if strings.Contains(rt, kw) && !strings.Contains(rt, "之") {
			return "core"
		}
	}
	return "arc"
}

func NormalizeNovelBible(nb *NovelBible) *NovelBible {
	return NormalizeNovelBibleWithCaps(nb, 36, 24, 24)
}

func NormalizeNovelVaultBible(nb *NovelBible) *NovelBible {
	return NormalizeNovelBibleWithCaps(nb, 120, 80, 100)
}

func NormalizeNovelBibleWithCaps(nb *NovelBible, maxChars, maxProps, maxScenes int) *NovelBible {
	if nb == nil {
		return nil
	}
	cp := *nb
	cp.ProjectID = strings.TrimSpace(cp.ProjectID)
	cp.Title = strings.TrimSpace(cp.Title)
	cp.Genre = strings.TrimSpace(cp.Genre)
	cp.EraSpec = strings.TrimSpace(cp.EraSpec)
	cp.WorldSummary = strings.TrimSpace(cp.WorldSummary)
	cp.Style = strings.TrimSpace(cp.Style)
	cp.NarrativePOV = NormalizeNovelPOV(cp.NarrativePOV)
	switch strings.ToLower(strings.TrimSpace(cp.NarratorMode)) {
	case "character":
		cp.NarratorMode = "character"
	default:
		cp.NarratorMode = "custom"
	}
	cp.NarratorCharacterID = strings.TrimSpace(cp.NarratorCharacterID)
	cp.NarratorVoiceID = strings.TrimSpace(cp.NarratorVoiceID)
	cp.NarratorVoicePrompt = strings.TrimSpace(cp.NarratorVoicePrompt)
	cp.NarratorAuditionLine = strings.TrimSpace(cp.NarratorAuditionLine)
	var chars []NovelCharacter
	for i, ch := range cp.Characters {
		name := strings.TrimSpace(ch.Name)
		app := strings.TrimSpace(ch.Appearance)
		wardrobe := strings.TrimSpace(ch.Wardrobe)
		var normLooks []NovelCharacterLook
		for lIdx, lk := range ch.Looks {
			lApp := strings.TrimSpace(lk.Appearance)
			lLbl := strings.TrimSpace(lk.Label)
			lSpecs := cleanAssetRefSpecs(lk.RefSpecs, "角色长相", firstStr(lApp, app), firstStr(name, lLbl))
			if lApp == "" && lLbl == "" && len(lSpecs) == 0 {
				continue
			}
			lID := strings.TrimSpace(lk.ID)
			if lID == "" {
				lID = fmt.Sprintf("look_%d", lIdx+1)
			}
			if lLbl == "" {
				if lIdx == 0 {
					lLbl = "默认常态"
				} else {
					lLbl = fmt.Sprintf("造型%d", lIdx+1)
				}
			}
			normLooks = append(normLooks, NovelCharacterLook{
				AssetReview: lk.AssetReview, ChapterKeys: lk.ChapterKeys,
				DeriveMode: lk.DeriveMode, SourceLookID: lk.SourceLookID,
				IsBaseModel:  lk.IsBaseModel,
				BaseRole:     strings.TrimSpace(lk.BaseRole),
				ID:           lID,
				Label:        lLbl,
				StyleID:      strings.TrimSpace(lk.StyleID),
				StylePinned:  lk.StylePinned && strings.TrimSpace(lk.StyleID) != "",
				PeriodTag:    strings.TrimSpace(lk.PeriodTag),
				Age:          strings.TrimSpace(lk.Age),
				BaseAge:      strings.TrimSpace(lk.BaseAge),
				Identity:     strings.TrimSpace(lk.Identity),
				OutfitScene:  strings.TrimSpace(lk.OutfitScene),
				Appearance:   lApp,
				VoiceID:      strings.TrimSpace(lk.VoiceID),
				VoicePrompt:  strings.TrimSpace(lk.VoicePrompt),
				AuditionLine: strings.TrimSpace(lk.AuditionLine),
				LockBaseRef:  lk.LockBaseRef,
				RefSpecs:     lSpecs,
			})
			if maxChars > 0 && len(normLooks) >= 12 {
				break
			}
		}
		topSpecs := cleanAssetRefSpecs(ch.RefSpecs, "角色长相", app, name)
		if len(normLooks) == 0 {
			fullApp := app
			if wardrobe != "" && !strings.Contains(fullApp, wardrobe) {
				if fullApp != "" {
					fullApp = fullApp + "；当前穿着：" + wardrobe
				} else {
					fullApp = wardrobe
				}
			}
			if name == "" && fullApp == "" && len(topSpecs) == 0 {
				continue
			}
			normLooks = []NovelCharacterLook{{
				ID:          "look_1",
				Label:       "默认常态",
				Appearance:  fullApp,
				LockBaseRef: true,
				RefSpecs:    topSpecs,
			}}
		}
		if name == "" {
			name = fmt.Sprintf("角色%d", i+1)
		}
		id := strings.TrimSpace(ch.ID)
		if id == "" {
			id = fmt.Sprintf("char_%d", i+1)
		}
		activeID := strings.TrimSpace(ch.ActiveLookID)
		activeIdx := 0
		for k, lk := range normLooks {
			if strings.EqualFold(lk.ID, activeID) || strings.EqualFold(lk.Label, activeID) {
				activeIdx = k
				break
			}
		}
		activeLook := normLooks[activeIdx]
		// If top-level Appearance/RefSpecs were updated by legacy callers on a single-look character, keep them synced.
		if len(normLooks) == 1 {
			if app != "" && activeLook.Appearance == "" {
				normLooks[0].Appearance = app
				activeLook = normLooks[0]
			}
			if len(topSpecs) > 0 && len(activeLook.RefSpecs) == 0 {
				normLooks[0].RefSpecs = topSpecs
				activeLook = normLooks[0]
			}
		}
		roleTag := strings.TrimSpace(ch.RoleTag)
		chars = append(chars, NovelCharacter{
			AssetReview: ch.AssetReview, ChapterKeys: ch.ChapterKeys,
			ID:           id,
			Name:         name,
			Aliases:      cleanStringList(ch.Aliases, 8),
			RoleTag:      roleTag,
			Scope:        NormalizeNovelAssetScope(ch.Scope, defaultCharacterScopeFromRoleTag(roleTag)),
			VoiceID:      strings.TrimSpace(ch.VoiceID),
			VoicePrompt:  strings.TrimSpace(ch.VoicePrompt),
			AuditionLine: strings.TrimSpace(ch.AuditionLine),
			BaseFeatures: strings.TrimSpace(ch.BaseFeatures),
			ActiveLookID: activeLook.ID,
			Looks:        normLooks,
			Appearance:   firstStr(activeLook.Appearance, app),
			Wardrobe:     wardrobe,
			RefSpecs:     activeLook.RefSpecs,
		})
		if maxChars > 0 && len(chars) >= maxChars {
			break
		}
	}
	cp.Characters = chars

	var props []NovelProp
	for i, pr := range cp.Props {
		name := strings.TrimSpace(pr.Name)
		desc := strings.TrimSpace(pr.Description)
		if name == "" && desc == "" && len(pr.RefSpecs) == 0 {
			continue
		}
		if name == "" {
			name = fmt.Sprintf("道具%d", i+1)
		}
		id := strings.TrimSpace(pr.ID)
		if id == "" {
			id = fmt.Sprintf("prop_%d", i+1)
		}
		var revCopy *int
		if pr.RevealedAtSegment != nil && *pr.RevealedAtSegment >= 0 {
			v := *pr.RevealedAtSegment
			revCopy = &v
		}
		props = append(props, NovelProp{
			AssetReview: pr.AssetReview, ChapterKeys: pr.ChapterKeys,
			ID:                id,
			Name:              name,
			Aliases:           cleanStringList(pr.Aliases, 8),
			Inscription:       strings.TrimSpace(pr.Inscription),
			RevealedAtSegment: revCopy,
			Scope:             NormalizeNovelAssetScope(pr.Scope, "arc"),
			Description:       desc,
			StyleID:           strings.TrimSpace(pr.StyleID),
			RefSpecs:          cleanAssetRefSpecs(pr.RefSpecs, "服装道具", desc, name),
		})
		if maxProps > 0 && len(props) >= maxProps {
			break
		}
	}
	cp.Props = props

	var scenes []NovelScene
	for i, sc := range cp.Scenes {
		name := strings.TrimSpace(sc.Name)
		desc := strings.TrimSpace(sc.Description)
		var normVars []NovelSceneVariant
		for vIdx, sv := range sc.Variants {
			vDesc := strings.TrimSpace(sv.Description)
			vLbl := strings.TrimSpace(sv.Label)
			vSpecs := cleanAssetRefSpecs(sv.RefSpecs, "场景氛围", firstStr(vDesc, desc), firstStr(name, vLbl))
			if vDesc == "" && vLbl == "" && len(vSpecs) == 0 {
				continue
			}
			vID := strings.TrimSpace(sv.ID)
			if vID == "" {
				vID = fmt.Sprintf("var_%d", vIdx+1)
			}
			if vLbl == "" {
				vLbl = fmt.Sprintf("状态%d", vIdx+1)
			}
			normVars = append(normVars, NovelSceneVariant{
				ID:          vID,
				Label:       vLbl,
				StyleID:     strings.TrimSpace(sv.StyleID),
				Description: vDesc,
				RefSpecs:    vSpecs,
			})
			if len(normVars) >= 8 {
				break
			}
		}
		topSpecs := cleanAssetRefSpecs(sc.RefSpecs, "场景氛围", desc, name)
		if name == "" && desc == "" && len(topSpecs) == 0 && len(normVars) == 0 {
			continue
		}
		if name == "" {
			name = fmt.Sprintf("场景%d", i+1)
		}
		id := strings.TrimSpace(sc.ID)
		if id == "" {
			id = fmt.Sprintf("scene_%d", i+1)
		}
		activeVarID := strings.TrimSpace(sc.ActiveVariantID)
		effDesc := desc
		effSpecs := topSpecs
		for _, sv := range normVars {
			if strings.EqualFold(sv.ID, activeVarID) || strings.EqualFold(sv.Label, activeVarID) {
				activeVarID = sv.ID
				if sv.Description != "" {
					effDesc = sv.Description
				}
				if len(sv.RefSpecs) > 0 {
					effSpecs = sv.RefSpecs
				}
				break
			}
		}
		scenes = append(scenes, NovelScene{
			AssetReview: sc.AssetReview, ChapterKeys: sc.ChapterKeys,
			ID:              id,
			Name:            name,
			Scope:           NormalizeNovelAssetScope(sc.Scope, "arc"),
			ActiveVariantID: activeVarID,
			Variants:        normVars,
			Description:     effDesc,
			RefSpecs:        effSpecs,
		})
		if maxScenes > 0 && len(scenes) >= maxScenes {
			break
		}
	}
	cp.Scenes = scenes
	return &cp
}

const novelAnchorMarker = "【本镜一致性设定锚点（跨分镜必须严格统一外貌、道具与环境细节）】"
const novelSceneFallbackMarker = "【本镜场景设定（仅作画面环境参考，不写入画面文字）】"

func stripNovelSceneFallback(raw string) string {
	idx := strings.Index(raw, novelSceneFallbackMarker)
	if idx < 0 {
		return raw
	}
	before := raw[:idx]
	rest := raw[idx:]
	if nl := strings.Index(rest, "\n\n"); nl >= 0 {
		return strings.TrimRight(before, " \t\n") + "\n\n" + strings.TrimLeft(rest[nl+2:], "\n")
	}
	return strings.TrimSpace(before)
}

func insertBeforeComicTheme(raw, block string) string {
	block = strings.TrimSpace(block)
	if block == "" || strings.Contains(raw, block) {
		return raw
	}
	if before, after, ok := strings.Cut(raw, "\n\n主题："); ok {
		return strings.TrimRight(before, "\n") + "\n\n" + block + "\n\n主题：" + after
	}
	if strings.HasPrefix(raw, "主题：") {
		return block + "\n\n" + raw
	}
	return strings.TrimSpace(block + "\n\n" + raw)
}

func stripNovelAnchorBlock(raw string) string {
	idx := strings.Index(raw, novelAnchorMarker)
	if idx < 0 {
		return strings.TrimSpace(raw)
	}
	return strings.TrimSpace(raw[:idx])
}

// stripNovelAnchorSceneLine removes the "- 场景（..." line from an anchor block.
// Returns "" if no character/prop anchor lines remain beneath the marker header
// (a lone first-person POV reminder without cast/props is dropped too).
func stripNovelAnchorSceneLine(block string) string {
	block = strings.TrimSpace(block)
	if block == "" {
		return ""
	}
	lines := strings.Split(block, "\n")
	if len(lines) == 0 {
		return ""
	}
	kept := make([]string, 0, len(lines))
	hasAssetLine := false
	header := lines[0]
	for _, ln := range lines[1:] {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "- 场景（") {
			continue
		}
		if !strings.HasPrefix(t, "- 画面文字视角提醒：") {
			hasAssetLine = true
		}
		kept = append(kept, ln)
	}
	if !hasAssetLine {
		return ""
	}
	return header + "\n" + strings.Join(kept, "\n")
}

// applySlideAutoAnchorOverrides applies per-slide inline take-over flags (#828)
// and marker safeguards so user-edited prompts never get duplicate scene or
// anchor blocks at generation, retry, or preview time.
func applySlideAutoAnchorOverrides(sl BatchSlidePlan, overrideText, anchorBlock, sceneFallback string) (string, string) {
	if sl.SkipAutoAnchor || (overrideText != "" && strings.Contains(overrideText, novelAnchorMarker)) {
		return "", ""
	}
	if sl.SkipAutoSceneAnchor || (overrideText != "" && strings.Contains(overrideText, novelSceneFallbackMarker)) {
		sceneFallback = ""
		anchorBlock = stripNovelAnchorSceneLine(anchorBlock)
	}
	return anchorBlock, sceneFallback
}

func defaultLayoutForNovelVisualKind(visualKind, formatStrategy, configuredLayout string, idx, total int) string {
	strategy := NormalizeFormatStrategy(formatStrategy)
	if strategy == FormatStrategySingleLayout && strings.TrimSpace(configuredLayout) != "" {
		return strings.TrimSpace(configuredLayout)
	}
	vk := strings.ToLower(strings.TrimSpace(visualKind))
	if vk == "" {
		if idx == 0 {
			if strategy == FormatStrategyComicStoryboard {
				vk = "comic_panel"
			} else {
				vk = "cover"
			}
		} else if total >= 3 && idx == total-1 {
			vk = "cliffhanger"
		} else {
			switch strategy {
			case FormatStrategyComicStoryboard:
				vk = "comic_panel"
			case FormatStrategySocialStoryCards:
				vk = "quote_card"
			case FormatStrategyInfographicDecode:
				if idx%2 == 1 {
					vk = "clue_infographic"
				} else {
					vk = "comic_panel"
				}
			default:
				if idx%3 == 0 {
					vk = "quote_card"
				} else {
					vk = "comic_panel"
				}
			}
		}
	}
	// Immersive default hybrid_promo strictly stays in narrative story/comic modes without
	// jarring explainer diagrams (IP-008 / IG-*), which belong to infographic_decode (#327).
	if strategy == FormatStrategyHybridPromo && (vk == "world_map" || vk == "clue_infographic") {
		vk = "comic_panel"
	}
	fastOpeningComicLayouts := []string{"SB-006", "SB-003", "SB-007", "SC-025"}
	comicLayouts := []string{"SB-006", "SB-003", "SB-007", "SC-025", "SB-002", "SB-008"}
	socialLayouts := []string{"SC-005", "SC-008", "SC-007", "SC-003", "SC-014", "SC-024"}
	infoLayouts := []string{"IG-002", "IG-004", "IG-005", "IG-008", "IG-009"}
	switch vk {
	case "cover":
		if strategy == FormatStrategyComicStoryboard {
			return "SB-004"
		}
		return "SC-001"
	case "world_map":
		return "IP-008"
	case "quote_card":
		return socialLayouts[idx%len(socialLayouts)]
	case "clue_infographic":
		return infoLayouts[idx%len(infoLayouts)]
	case "cliffhanger":
		if strategy == FormatStrategyComicStoryboard {
			return "SB-005"
		}
		return "SC-014"
	default:
		if idx < 3 {
			return fastOpeningComicLayouts[idx%len(fastOpeningComicLayouts)]
		}
		return comicLayouts[idx%len(comicLayouts)]
	}
}

func resolveCharacterLookForSlide(ch NovelCharacter, sl BatchSlidePlan, inlineLookOverrides map[string]string) NovelCharacterLook {
	wanted := ""
	if inlineLookOverrides != nil {
		wanted = strings.TrimSpace(inlineLookOverrides[ch.ID])
	}
	if wanted == "" && len(sl.CharacterLooks) > 0 {
		for k, v := range sl.CharacterLooks {
			kt := strings.TrimSpace(k)
			if strings.EqualFold(kt, ch.ID) || strings.EqualFold(kt, ch.Name) {
				wanted = strings.TrimSpace(v)
				break
			}
		}
	}
	if wanted == "" {
		wanted = strings.TrimSpace(ch.ActiveLookID)
	}
	if len(ch.Looks) > 0 {
		if wanted != "" {
			for _, lk := range ch.Looks {
				if strings.EqualFold(strings.TrimSpace(lk.ID), wanted) || strings.EqualFold(strings.TrimSpace(lk.Label), wanted) {
					return lk
				}
			}
		}
		return ch.Looks[0]
	}
	desc := strings.TrimSpace(ch.Appearance)
	if ch.Wardrobe != "" && !strings.Contains(desc, ch.Wardrobe) {
		desc = strings.TrimSpace(desc + "；当前穿着：" + ch.Wardrobe)
	}
	return NovelCharacterLook{
		ID:         "look_1",
		Label:      "默认常态",
		Appearance: desc,
		RefSpecs:   ch.RefSpecs,
	}
}

func firstValidVisualRef(ch NovelCharacter, lk NovelCharacterLook) (generateItemRef, bool) {
	find := func(list []generateItemRef) (generateItemRef, bool) {
		for _, sp := range list {
			if strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)) != "" {
				return sp, true
			}
		}
		return generateItemRef{}, false
	}
	if sp, ok := find(lk.RefSpecs); ok {
		return sp, true
	}
	if len(ch.Looks) > 0 {
		if sp, ok := find(ch.Looks[0].RefSpecs); ok {
			return sp, true
		}
	}
	return find(ch.RefSpecs)
}

func resolveSceneVariantForSlide(sc NovelScene, sl BatchSlidePlan, inlineVarID string) (label string, desc string, specs []generateItemRef) {
	wanted := firstStr(strings.TrimSpace(inlineVarID), strings.TrimSpace(sl.SceneVariantID), strings.TrimSpace(sc.ActiveVariantID))
	if wanted != "" && len(sc.Variants) > 0 {
		for _, sv := range sc.Variants {
			if strings.EqualFold(strings.TrimSpace(sv.ID), wanted) || strings.EqualFold(strings.TrimSpace(sv.Label), wanted) {
				d := firstStr(strings.TrimSpace(sv.Description), strings.TrimSpace(sc.Description))
				r := sv.RefSpecs
				if len(r) == 0 {
					r = sc.RefSpecs
				}
				return strings.TrimSpace(sv.Label), d, r
			}
		}
	}
	return "", strings.TrimSpace(sc.Description), sc.RefSpecs
}

// assembleNovelSlideRefsAndAnchors resolves on-stage characters (<=3 refs, look-aware #331),
// key props (<=2 refs), and active scene (<=1 ref, variant-aware #331) within the 6-reference
// budget, while always returning a structured textual anchor block (#310).
func assembleNovelSlideRefsAndAnchors(bible *NovelBible, sl BatchSlidePlan, idx int, ipMode string) ([]generateItemRef, string) {
	specs, anchor, _ := novelScript{}.slideAssetsWithSceneFallback(bible, sl, idx, ipMode)
	return specs, anchor
}

func (sc novelScript) slideAssets(bible *NovelBible, sl BatchSlidePlan, idx int, ipMode string) ([]generateItemRef, string) {
	specs, anchor, _ := sc.slideAssetsWithSceneFallback(bible, sl, idx, ipMode)
	return specs, anchor
}

func (sc novelScript) slideAssetsWithSceneFallback(bible *NovelBible, sl BatchSlidePlan, idx int, ipMode string) ([]generateItemRef, string, string) {
	if bible == nil {
		return nil, "", ""
	}
	charByKey := map[string]NovelCharacter{}
	for _, ch := range bible.Characters {
		if ch.ID != "" {
			charByKey[strings.ToLower(strings.TrimSpace(ch.ID))] = ch
		}
		if ch.Name != "" {
			charByKey[strings.ToLower(strings.TrimSpace(ch.Name))] = ch
		}
		for _, al := range ch.Aliases {
			if strings.TrimSpace(al) != "" {
				charByKey[strings.ToLower(strings.TrimSpace(al))] = ch
			}
		}
	}
	propByKey := map[string]NovelProp{}
	for _, pr := range bible.Props {
		if pr.ID != "" {
			propByKey[strings.ToLower(strings.TrimSpace(pr.ID))] = pr
		}
		if pr.Name != "" {
			propByKey[strings.ToLower(strings.TrimSpace(pr.Name))] = pr
		}
	}
	sceneByKey := map[string]NovelScene{}
	for _, sc := range bible.Scenes {
		if sc.ID != "" {
			sceneByKey[strings.ToLower(strings.TrimSpace(sc.ID))] = sc
		}
		if sc.Name != "" {
			sceneByKey[strings.ToLower(strings.TrimSpace(sc.Name))] = sc
		}
	}

	seenChar := map[string]bool{}
	inlineLookMap := map[string]string{}
	var activeChars []NovelCharacter
	for _, cid := range sl.CharacterIDs {
		rawToken := strings.TrimSpace(cid)
		lookPart := ""
		if colon := strings.IndexByte(rawToken, ':'); colon > 0 {
			lookPart = strings.TrimSpace(rawToken[colon+1:])
			rawToken = strings.TrimSpace(rawToken[:colon])
		}
		k := strings.ToLower(rawToken)
		if ch, ok := charByKey[k]; ok && !seenChar[ch.ID] {
			seenChar[ch.ID] = true
			if lookPart != "" {
				inlineLookMap[ch.ID] = lookPart
			}
			activeChars = append(activeChars, ch)
		}
	}
	// A scripted shot can show an unlisted character or an empty location.
	// Never cast the narrator just because this is the opening page.
	if len(sc.pages) == 0 && len(activeChars) == 0 && len(bible.Characters) > 0 {
		vk := strings.ToLower(strings.TrimSpace(sl.VisualKind))
		if vk == "world_map" {
			for _, ch := range bible.Characters {
				activeChars = append(activeChars, ch)
				if len(activeChars) >= 3 {
					break
				}
			}
		} else if idx == 0 || sl.Role == "cover" {
			activeChars = append(activeChars, bible.Characters[0])
		}
	}

	seenProp := map[string]bool{}
	var activeProps []NovelProp
	for _, pid := range sl.PropIDs {
		k := strings.ToLower(strings.TrimSpace(pid))
		if pr, ok := propByKey[k]; ok && !seenProp[pr.ID] {
			seenProp[pr.ID] = true
			activeProps = append(activeProps, pr)
		}
	}

	var activeScene *NovelScene
	inlineSceneVar := ""
	if rawScene := strings.TrimSpace(sl.SceneID); rawScene != "" {
		if colon := strings.IndexByte(rawScene, ':'); colon > 0 {
			inlineSceneVar = strings.TrimSpace(rawScene[colon+1:])
			rawScene = strings.TrimSpace(rawScene[:colon])
		}
		if sc, ok := sceneByKey[strings.ToLower(rawScene)]; ok {
			cp := sc
			activeScene = &cp
		}
	}

	var anchorLines []string
	if era := strings.TrimSpace(bible.EraSpec); era != "" {
		anchorLines = append(anchorLines, "- 年代与器物服制锚点："+firstNRunes(era, 80))
	}
	if ws := strings.TrimSpace(bible.WorldSummary); ws != "" {
		anchorLines = append(anchorLines, "- 世界观基调："+firstNRunes(ws, 90))
	}
	resolvedLooks := map[string]NovelCharacterLook{}
	for _, ch := range activeChars {
		lk := resolveCharacterLookForSlide(ch, sl, inlineLookMap)
		resolvedLooks[ch.ID] = lk
		_, hasRef := firstValidVisualRef(ch, lk)
		isEphemeralNoRef := !hasRef && NormalizeNovelAssetScope(ch.Scope, "arc") == "ephemeral"
		desc := strings.TrimSpace(lk.Appearance)
		if ch.BaseFeatures != "" && !strings.Contains(desc, ch.BaseFeatures) {
			if desc != "" {
				desc = strings.TrimSpace(ch.BaseFeatures) + "；" + desc
			} else {
				desc = strings.TrimSpace(ch.BaseFeatures)
			}
		}
		if desc == "" {
			var fallbackParts []string
			seenPart := map[string]bool{}
			for _, rawPart := range []string{
				strings.TrimSpace(ch.Appearance),
				strings.TrimSpace(ch.Wardrobe),
				strings.TrimSpace(lk.OutfitScene),
				strings.TrimSpace(lk.Identity),
				strings.TrimSpace(lk.Age),
				strings.TrimSpace(ch.RoleTag),
			} {
				if rawPart == "" || seenPart[rawPart] {
					continue
				}
				seenPart[rawPart] = true
				fallbackParts = append(fallbackParts, rawPart)
			}
			desc = strings.Join(fallbackParts, "；")
		}
		if desc == "" && !isEphemeralNoRef {
			continue
		}
		tagParts := []string{}
		if ch.RoleTag != "" {
			tagParts = append(tagParts, ch.RoleTag)
		}
		if lk.Label != "" && lk.Label != "默认常态" {
			tagParts = append(tagParts, lk.Label)
		}
		tag := ""
		if len(tagParts) > 0 {
			tag = "（" + strings.Join(tagParts, " · ") + "）"
		}
		var line string
		if desc == "" {
			line = fmt.Sprintf("- 出场人物「%s」%s：按本镜剧情与时代背景绘制（无参考图，请结合剧情保持基础特征稳定）", ch.Name, tag)
		} else {
			line = fmt.Sprintf("- 出场人物「%s」%s：%s", ch.Name, tag, desc)
			if isEphemeralNoRef {
				line += "（无参考图，请严格按以上文字外貌绘制）"
			}
		}
		anchorLines = append(anchorLines, line)
	}
	for _, pr := range activeProps {
		if strings.TrimSpace(pr.Description) != "" {
			anchorLines = append(anchorLines, fmt.Sprintf("- 关键道具「%s」：%s", pr.Name, strings.TrimSpace(pr.Description)))
		}
	}
	var sceneVarLabel, sceneDesc, sceneAnchorLine string
	var sceneSpecs []generateItemRef
	if activeScene != nil {
		sceneVarLabel, sceneDesc, sceneSpecs = resolveSceneVariantForSlide(*activeScene, sl, inlineSceneVar)
		if sceneDesc != "" {
			scTitle := activeScene.Name
			if sceneVarLabel != "" {
				scTitle += " · " + sceneVarLabel
			}
			sceneAnchorLine = fmt.Sprintf("场景（如果主题中有非当下的脑补情节请自行完善）：%s｜地点设定：%s", scTitle, sceneDesc)
			anchorLines = append(anchorLines, "- "+sceneAnchorLine)
		}
	}
	if NormalizeNovelPOV(bible.NarrativePOV) == "first_person" && len(anchorLines) > 0 {
		anchorLines = append(anchorLines, "- 画面文字视角提醒：若画面包含旁白或气泡文案，保持第一人称「我」的口吻，对主角亲属使用自然称呼（如父亲/母亲/爹/娘/爸/妈），切勿将上方用于识人的「姓+亲属」角色标签直接照搬到画面文字中")
	}

	var anchorBlock string
	if len(anchorLines) > 0 {
		anchorBlock = novelAnchorMarker + "\n" + strings.Join(anchorLines, "\n")
	}
	sceneFallback := ""
	if sceneAnchorLine != "" {
		sceneFallback = novelSceneFallbackMarker + sceneAnchorLine
	}

	allowVisualRefs := NormalizeIPRefMode(ipMode) != IPRefModeNone && (sl.UseRef == nil || *sl.UseRef)
	if !allowVisualRefs {
		return nil, anchorBlock, sceneFallback
	}

	seenRefPath := map[string]bool{}
	var specs []generateItemRef
	addSpec := func(raw generateItemRef, role, label, note string, capTotal int) {
		if len(specs) >= capTotal || len(specs) >= 6 {
			return
		}
		p := strings.TrimSpace(firstStr(raw.Path, raw.LocalPath))
		if p == "" {
			return
		}
		key := strings.ToLower(p)
		if seenRefPath[key] {
			return
		}
		seenRefPath[key] = true
		raw.Path = p
		raw.LocalPath = ""
		raw.Role = role
		raw.Label = label
		raw.Note = note
		specs = append(specs, raw)
	}

	charRefCap := 3
	for _, ch := range activeChars {
		if len(specs) >= charRefCap {
			break
		}
		lk := resolvedLooks[ch.ID]
		refSpec, hasRef := firstValidVisualRef(ch, lk)
		if !hasRef {
			continue
		}
		chDesc := strings.TrimSpace(lk.Appearance)
		if ch.BaseFeatures != "" && !strings.Contains(chDesc, ch.BaseFeatures) {
			chDesc = strings.TrimSpace(ch.BaseFeatures + "；" + chDesc)
		}
		lookNote := ""
		if lk.Label != "" && lk.Label != "默认常态" {
			lookNote = "（当前造型：" + lk.Label + "）"
		}
		note := fmt.Sprintf("出场人物「%s」%s定妆基准：%s。必须严格保持该角色五官骨相与本造型服饰，严禁与其他角色混脸", ch.Name, lookNote, firstStr(chDesc, "保持参考图角色形象一致"))
		addSpec(refSpec, "角色长相", ch.Name, note, charRefCap)
	}

	propRefCap := len(specs) + 2
	if propRefCap > 5 {
		propRefCap = 5
	}
	for _, pr := range activeProps {
		if len(specs) >= propRefCap {
			break
		}
		if len(pr.RefSpecs) == 0 {
			continue
		}
		note := fmt.Sprintf("本镜关键道具「%s」造型基准：%s。严格保持材质、颜色与造型细节一致", pr.Name, firstStr(strings.TrimSpace(pr.Description), "保持参考图道具特征一致"))
		addSpec(pr.RefSpecs[0], "服装道具", pr.Name, note, propRefCap)
	}

	hasSceneRef := false
	if activeScene != nil && len(sceneSpecs) > 0 && len(specs) < 6 {
		beforeLen := len(specs)
		scLabel := activeScene.Name
		if sceneVarLabel != "" {
			scLabel += " · " + sceneVarLabel
		}
		note := fmt.Sprintf("本镜场景「%s」空间与光影基准：%s。仅参考环境建筑结构与光影色调，不要引入多余路人", scLabel, firstStr(sceneDesc, "保持参考图环境与光影氛围一致"))
		addSpec(sceneSpecs[0], "场景氛围", scLabel, note, 6)
		hasSceneRef = len(specs) > beforeLen
	}
	if hasSceneRef {
		sceneFallback = ""
	}

	return specs, anchorBlock, sceneFallback
}

func boolPtr(v bool) *bool { return &v }

// ensureNovelSlideHasCharacter guarantees a planned comic storyboard slide has
// at least one valid character ID whenever the novel bible defines characters (#829).
// Priority: dialogue speaker -> explicit name in slide text -> nearest neighbor slide -> first bible character.
func ensureNovelSlideHasCharacter(sl *BatchSlidePlan, bible *NovelBible, neighbors []BatchSlidePlan, slideIdx int, charLookup map[string]string, slideText string) {
	if sl == nil || bible == nil || len(bible.Characters) == 0 || len(sl.CharacterIDs) > 0 {
		return
	}
	valid := make(map[string]bool, len(bible.Characters))
	for _, ch := range bible.Characters {
		if id := strings.TrimSpace(ch.ID); id != "" {
			valid[id] = true
		}
	}
	pick := func(id string) bool {
		id = strings.TrimSpace(id)
		if id != "" && valid[id] {
			sl.CharacterIDs = []string{id}
			return true
		}
		return false
	}
	// 1. Prefer dialogue speaker on this slide.
	for _, dlg := range sl.OnScreenDialogues {
		if pick(dlg.CharacterID) {
			return
		}
		if cname := strings.ToLower(strings.TrimSpace(dlg.CharacterName)); cname != "" && charLookup != nil {
			if pick(charLookup[cname]) {
				return
			}
		}
	}
	// 2. Prefer character explicitly named in this slide's text.
	if text := strings.TrimSpace(slideText); text != "" {
		for _, ch := range bible.Characters {
			name := strings.TrimSpace(ch.Name)
			if name != "" && strings.Contains(text, name) && pick(ch.ID) {
				return
			}
		}
	}
	// 3. Inherit from the nearest populated neighboring slide (preferring previous slide for continuity).
	for dist := 1; dist < len(neighbors); dist++ {
		if prev := slideIdx - dist; prev >= 0 && prev < len(neighbors) {
			for _, cid := range neighbors[prev].CharacterIDs {
				if pick(cid) {
					return
				}
			}
		}
		if next := slideIdx + dist; next >= 0 && next < len(neighbors) {
			for _, cid := range neighbors[next].CharacterIDs {
				if pick(cid) {
					return
				}
			}
		}
	}
	// 4. Fallback to the first character in the bible (protagonist).
	pick(bible.Characters[0].ID)
}

var (
	rePastRecallCue = regexp.MustCompile(`(?:那时|当时|彼时|当年|昔日|曾经|从前|以前|那晚|那夜|此前|先前|年幼时|小时候|幼时|[\p{Han}]{1,4}时)[^。！？；\n]{0,14}(?:伤|血|战损|穿着|披着|戴着|负伤|受伤|重伤)`)
	reLookSwitchCue = regexp.MustCompile(`换上|换了|换回|换穿|换下|换掉|脱下|脱去|褪下|卸下|卸去|卸甲|穿上|披上|罩上|套上|戴上|摘下|揭下|蒙面|易容|伪装|乔装|变装|变身|化形|染血|溅血|血污|浑身是血|满身是血|负伤|重伤|吐血|撕裂|破损|淋雨|湿透`)
)

func slideHasExplicitLookSwitchCue(sl BatchSlidePlan) bool {
	var parts []string
	if t := strings.TrimSpace(sl.Theme); t != "" {
		parts = append(parts, t)
	}
	if t := strings.TrimSpace(sl.Title); t != "" {
		parts = append(parts, t)
	}
	for _, d := range sl.OnScreenDialogues {
		if l := strings.TrimSpace(d.Line); l != "" {
			parts = append(parts, l)
		}
	}
	cleaned := rePastRecallCue.ReplaceAllString(strings.Join(parts, "\n"), " ")
	return reLookSwitchCue.MatchString(cleaned)
}

// stabilizeIntraSceneLooks eliminates isolated A -> B -> A mid-scene look flickers
// caused by stray keyword guesses while preserving genuine mid-scene transitions
// (e.g. A -> A -> B -> B, explicit costume/injury cues, [用户指定], or LookDirectives) (#831).
func stabilizeIntraSceneLooks(slides []BatchSlidePlan, bible *NovelBible) {
	if len(slides) < 3 || bible == nil || len(bible.Characters) == 0 {
		return
	}
	protectedCharLook := map[string]bool{}
	protectedChar := map[string]bool{}
	for _, note := range bible.ShotLookNotes {
		if !strings.Contains(note, "[用户指定]") {
			continue
		}
		for _, ch := range bible.Characters {
			if ch.ID != "" && strings.Contains(note, "("+ch.ID+")") {
				for _, lk := range ch.Looks {
					if lk.ID != "" && strings.Contains(note, "("+lk.ID+")") {
						protectedCharLook[ch.ID+"|"+lk.ID] = true
					}
				}
			}
		}
	}
	for _, d := range bible.LookDirectives {
		if strings.TrimSpace(d.SwitchToLookID) != "" || strings.TrimSpace(d.SwitchTrigger) != "" {
			if cid := strings.TrimSpace(d.CharacterID); cid != "" {
				protectedChar[cid] = true
			}
		}
	}

	// Process each contiguous run sharing the same non-empty sceneId.
	for start := 0; start < len(slides); {
		sid := strings.TrimSpace(slides[start].SceneID)
		end := start + 1
		if sid != "" {
			for end < len(slides) && strings.EqualFold(strings.TrimSpace(slides[end].SceneID), sid) {
				end++
			}
		}
		if sid == "" || end-start < 3 {
			start = end
			continue
		}
		for _, ch := range bible.Characters {
			if len(ch.Looks) <= 1 || protectedChar[ch.ID] {
				continue
			}
			defaultLookID := resolveCharacterLookForSlide(ch, BatchSlidePlan{}, nil).ID
			type app struct {
				slideIdx int
				lookID   string
			}
			var seq []app
			for i := start; i < end; i++ {
				present := false
				for _, cid := range slides[i].CharacterIDs {
					if strings.EqualFold(strings.TrimSpace(cid), ch.ID) {
						present = true
						break
					}
				}
				if !present {
					continue
				}
				seq = append(seq, app{
					slideIdx: i,
					lookID:   resolveCharacterLookForSlide(ch, slides[i], nil).ID,
				})
			}
			if len(seq) < 3 {
				continue
			}
			for pass := 0; pass < 2; pass++ {
				changed := false
				for k := 1; k < len(seq)-1; k++ {
					prevL := seq[k-1].lookID
					curL := seq[k].lookID
					nextL := seq[k+1].lookID
					if prevL == "" || prevL != nextL || curL == prevL {
						continue
					}
					if protectedCharLook[ch.ID+"|"+curL] {
						continue
					}
					if slideHasExplicitLookSwitchCue(slides[seq[k].slideIdx]) {
						continue
					}
					seq[k].lookID = prevL
					sl := &slides[seq[k].slideIdx]
					if strings.EqualFold(prevL, defaultLookID) {
						if len(sl.CharacterLooks) > 0 {
							delete(sl.CharacterLooks, ch.ID)
							if len(sl.CharacterLooks) == 0 {
								sl.CharacterLooks = nil
							}
						}
					} else {
						if sl.CharacterLooks == nil {
							sl.CharacterLooks = map[string]string{}
						}
						sl.CharacterLooks[ch.ID] = prevL
					}
					changed = true
				}
				if !changed {
					break
				}
			}
		}
		start = end
	}
}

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
	parts = append(parts, "wf:"+NormalizeWorkflowKind(b.WorkflowKind))
	parts = append(parts, "fmt:"+NormalizeFormatStrategy(b.FormatStrategy))
	if NormalizeFormatStrategy(b.FormatStrategy) == FormatStrategyCustom && b.CustomLayoutStrategy != nil {
		parts = append(parts, "cls:"+b.CustomLayoutStrategy.Fingerprint())
	}
	if b.NovelBible != nil {
		parts = append(parts, "era:"+b.NovelBible.EraSpec)
		for _, ch := range b.NovelBible.Characters {
			refP := ""
			if len(ch.RefSpecs) > 0 {
				refP = strings.ToLower(strings.TrimSpace(firstStr(ch.RefSpecs[0].Path, ch.RefSpecs[0].LocalPath)))
			}
			var lkParts []string
			for _, lk := range ch.Looks {
				lp := ""
				if len(lk.RefSpecs) > 0 {
					lp = strings.ToLower(strings.TrimSpace(firstStr(lk.RefSpecs[0].Path, lk.RefSpecs[0].LocalPath)))
				}
				lkParts = append(lkParts, lk.ID+":"+lk.Appearance+":"+lp)
			}
			parts = append(parts, "nc:"+ch.ID+"|"+ch.Name+"|"+ch.ActiveLookID+"|"+ch.Appearance+"|"+refP+"|"+strings.Join(lkParts, ","))
		}
		for _, pr := range b.NovelBible.Props {
			refP := ""
			if len(pr.RefSpecs) > 0 {
				refP = strings.ToLower(strings.TrimSpace(firstStr(pr.RefSpecs[0].Path, pr.RefSpecs[0].LocalPath)))
			}
			parts = append(parts, "np:"+pr.ID+"|"+pr.Name+"|"+pr.Description+"|"+refP)
		}
		for _, sc := range b.NovelBible.Scenes {
			refP := ""
			if len(sc.RefSpecs) > 0 {
				refP = strings.ToLower(strings.TrimSpace(firstStr(sc.RefSpecs[0].Path, sc.RefSpecs[0].LocalPath)))
			}
			parts = append(parts, "ns:"+sc.ID+"|"+sc.Name+"|"+sc.Description+"|"+refP)
		}
	}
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
	if n > 20 {
		return 20
	}
	return n
}

func clampNovelImageCount(n, fallback int) int {
	if n <= 0 {
		n = fallback
	}
	if n <= 0 {
		n = 8
	}
	if n < 1 {
		return 1
	}
	if n > 20 {
		return 20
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
	b.WorkflowKind = NormalizeWorkflowKind(b.WorkflowKind)
	if b.WorkflowKind == WorkflowKindNovelPromo || b.FormatStrategy != "" {
		b.FormatStrategy = NormalizeFormatStrategy(b.FormatStrategy)
	}
	if b.CustomLayoutStrategy != nil {
		b.CustomLayoutStrategy = NormalizeCustomLayoutStrategy(b.CustomLayoutStrategy)
	}
	if b.NovelBible != nil {
		b.NovelBible = NormalizeNovelBible(b.NovelBible)
	}
	if b.RunQuotaRemaining < 0 {
		b.RunQuotaRemaining = 0
	}
	if b.RunQuotaTarget < 0 {
		b.RunQuotaTarget = 0
	}
	if b.RunQuotaCompleted < 0 {
		b.RunQuotaCompleted = 0
	}
	if b.NovelAutopilot != nil {
		ap := b.NovelAutopilot
		ap.BookID = strings.TrimSpace(ap.BookID)
		ap.ProjectID = strings.TrimSpace(ap.ProjectID)
		if ap.NextStartRune < 0 {
			ap.NextStartRune = 0
		}
		if ap.WindowRunes <= 0 {
			ap.WindowRunes = 12000
		}
		if ap.SplitMode != "single" {
			ap.SplitMode = "episodes"
		}
		ap.NarrativePOV = NormalizeNovelPOV(ap.NarrativePOV)
		ap.AdaptStyle = NormalizeNovelAdaptStyle(ap.AdaptStyle)
		ap.Direction = strings.TrimSpace(ap.Direction)
		ap.AnalyzeModelRef = strings.TrimSpace(ap.AnalyzeModelRef)
		ap.AssetImageModelRef = strings.TrimSpace(ap.AssetImageModelRef)
		if ap.AssetResolution != "2k" && ap.AssetResolution != "4k" {
			ap.AssetResolution = "1k"
		}
		if len(ap.SegmentQueue) > 0 {
			cleanQ := make([]int, 0, len(ap.SegmentQueue))
			for _, idx := range ap.SegmentQueue {
				if idx >= 0 {
					cleanQ = append(cleanQ, idx)
				}
			}
			ap.SegmentQueue = cleanQ
		}
	}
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
	if b.WorkflowKind == WorkflowKindNovelPromo {
		// Existing canvas batches may predate the director's fixed text defaults.
		// Default ComicNarration, ComicBubble, and ComicGraphicText to true unless
		// explicitly disabled by a non-canvas caller (#980).
		if b.NodeID != "" {
			b.VisualConfig.ComicNarration = boolPtr(true)
			b.VisualConfig.ComicBubble = boolPtr(true)
			b.VisualConfig.ComicGraphicText = true
		} else {
			if b.VisualConfig.ComicNarration == nil {
				b.VisualConfig.ComicNarration = boolPtr(true)
			}
			if b.VisualConfig.ComicBubble == nil {
				b.VisualConfig.ComicBubble = boolPtr(true)
			}
			if !b.VisualConfig.ComicGraphicText && !strings.EqualFold(strings.TrimSpace(b.VisualConfig.Mode), "pure-image") {
				b.VisualConfig.ComicGraphicText = true
			}
		}
		b.VisualConfig.Mode = novelGraphicMode(b.VisualConfig.ComicGraphicText)
	} else if strings.TrimSpace(b.VisualConfig.Mode) == "" {
		b.VisualConfig.Mode = "graphic-text"
	}
	b.CopyConfig.Platform = normalizeCanvasCopyPlatform(b.CopyConfig.Platform)
	if strings.TrimSpace(b.CopyConfig.Tone) == "" {
		b.CopyConfig.Tone = firstStr(b.Persona.Tone, "干货种草")
	}
	isNovel := b.WorkflowKind == WorkflowKindNovelPromo
	defCount := clampBatchImageCount(b.Persona.DefaultImageCount, 6)
	if isNovel {
		defCount = clampNovelImageCount(b.Persona.DefaultImageCount, 8)
	}
	b.Persona.DefaultImageCount = defCount
	for i := range b.Items {
		it := &b.Items[i]
		if strings.TrimSpace(it.ID) == "" {
			it.ID = "tp_" + newShortID()
		}
		it.Index = i
		it.Topic = strings.TrimSpace(it.Topic)
		it.SourceLabel = strings.TrimSpace(it.SourceLabel)
		it.Angle = strings.TrimSpace(it.Angle)
		it.OpeningHook = strings.TrimSpace(it.OpeningHook)
		it.SourceExcerpt = strings.TrimSpace(it.SourceExcerpt)
		it.Payoff = strings.TrimSpace(it.Payoff)
		it.Cliffhanger = strings.TrimSpace(it.Cliffhanger)
		it.Suspense = strings.TrimSpace(it.Suspense)
		it.StyleOverride = strings.TrimSpace(it.StyleOverride)
		it.ResolvedStyle = strings.TrimSpace(it.ResolvedStyle)
		if it.ImageCountAuto {
			if len(it.PlanSlides) > 0 {
				it.ImageCount = len(it.PlanSlides)
			} else if it.ImageCount < 0 {
				it.ImageCount = 0
			} else if it.ImageCount > 20 {
				it.ImageCount = 20
			}
		} else if isNovel {
			it.ImageCount = clampNovelImageCount(it.ImageCount, defCount)
		} else {
			it.ImageCount = clampBatchImageCount(it.ImageCount, defCount)
		}
		for sIdx := range it.PlanSlides {
			it.PlanSlides[sIdx].CharacterIDs = cleanStringList(it.PlanSlides[sIdx].CharacterIDs, 6)
			it.PlanSlides[sIdx].PropIDs = cleanStringList(it.PlanSlides[sIdx].PropIDs, 4)
			it.PlanSlides[sIdx].SceneID = strings.TrimSpace(it.PlanSlides[sIdx].SceneID)
			it.PlanSlides[sIdx].SceneVariantID = strings.TrimSpace(it.PlanSlides[sIdx].SceneVariantID)
			it.PlanSlides[sIdx].VisualKind = strings.TrimSpace(it.PlanSlides[sIdx].VisualKind)
			if len(it.PlanSlides[sIdx].CharacterLooks) > 0 {
				cleanedLooks := map[string]string{}
				for ck, cv := range it.PlanSlides[sIdx].CharacterLooks {
					ckt, cvt := strings.TrimSpace(ck), strings.TrimSpace(cv)
					if ckt != "" && cvt != "" {
						cleanedLooks[ckt] = cvt
					}
				}
				if len(cleanedLooks) > 0 {
					it.PlanSlides[sIdx].CharacterLooks = cleanedLooks
				} else {
					it.PlanSlides[sIdx].CharacterLooks = nil
				}
			}
		}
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
//   - "选题内容	6	FA-002"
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
		} else if strings.Contains(normalizedSep, "	") {
			cols = strings.Split(normalizedSep, "	")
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
			if strings.TrimSpace(inc.SourceLabel) != "" {
				merged.SourceLabel = strings.TrimSpace(inc.SourceLabel)
			}
			if strings.TrimSpace(inc.Angle) != "" {
				merged.Angle = strings.TrimSpace(inc.Angle)
			}
			if strings.TrimSpace(inc.OpeningHook) != "" {
				merged.OpeningHook = strings.TrimSpace(inc.OpeningHook)
			}
			if strings.TrimSpace(inc.SourceExcerpt) != "" {
				merged.SourceExcerpt = strings.TrimSpace(inc.SourceExcerpt)
			}
			if strings.TrimSpace(inc.Payoff) != "" {
				merged.Payoff = strings.TrimSpace(inc.Payoff)
			}
			if strings.TrimSpace(inc.Cliffhanger) != "" {
				merged.Cliffhanger = strings.TrimSpace(inc.Cliffhanger)
			}
			if strings.TrimSpace(inc.Suspense) != "" {
				merged.Suspense = strings.TrimSpace(inc.Suspense)
			}
			merged.ImageCountAuto = inc.ImageCountAuto
			if merged.ImageCountAuto {
				if inc.ImageCount > 0 {
					merged.ImageCount = clampBatchImageCount(inc.ImageCount, defaultCount)
				} else if len(merged.PlanSlides) > 0 {
					merged.ImageCount = len(merged.PlanSlides)
				} else {
					merged.ImageCount = 0
				}
			} else {
				merged.ImageCount = clampBatchImageCount(inc.ImageCount, defaultCount)
			}
			nextOverride := strings.TrimSpace(inc.StyleOverride)
			if !strings.EqualFold(merged.StyleOverride, nextOverride) {
				merged.ResolvedStyle = ""
				merged.StyleReason = ""
			}
			merged.StyleOverride = nextOverride
			merged.AutoAppended = prev.AutoAppended || inc.AutoAppended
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
		if ni.ImageCountAuto {
			if len(ni.PlanSlides) > 0 {
				ni.ImageCount = clampBatchImageCount(len(ni.PlanSlides), defaultCount)
			} else if ni.ImageCount > 0 {
				ni.ImageCount = clampBatchImageCount(ni.ImageCount, defaultCount)
			} else {
				ni.ImageCount = 0
			}
		} else {
			ni.ImageCount = clampBatchImageCount(ni.ImageCount, defaultCount)
		}
		ni.StyleOverride = strings.TrimSpace(ni.StyleOverride)
		if ni.Enabled {
			ni.Status = "pending"
		} else {
			ni.Status = "skipped"
		}
		out = append(out, ni)
	}

	// Preserve any previously completed items or autopilot-appended episodes omitted from a partial re-sync.
	for _, ex := range existing {
		if !used[ex.ID] && (ex.Status == "done" || ex.AutoAppended) {
			out = append(out, ex)
		}
	}

	for i := range out {
		out[i].Index = i
	}
	return out
}
