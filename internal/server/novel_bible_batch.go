package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/providers"
)

var (
	// batchBibleWindowSize controls how many chapters are scanned in one LLM call
	// before advancing the rolling virtual vault & continuity anchor (#395).
	batchBibleWindowSize = 2
	// chapterDecomposeMaxConcurrency bounds Stage-1 parallel chapter decomposition workers (#407).
	chapterDecomposeMaxConcurrency = 3
	// batchBibleCallTimeout bounds a single micro-window LLM call before adaptive bisection/compaction (#395).
	batchBibleCallTimeout = 95 * time.Second
	// batchBibleCompactTimeout bounds a compact 1-chapter fallback retry (#395).
	batchBibleCompactTimeout = 110 * time.Second
)

var errBatchScanBadJSON = errors.New("batch_scan_bad_json")

func normalizeBatchAssetScope(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "core", "arc", "ephemeral":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return fallback
	}
}

func cloneStringMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		ck := strings.TrimSpace(k)
		cv := strings.TrimSpace(v)
		if ck != "" && cv != "" {
			out[ck] = cv
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneChapterContinuityState(in *ChapterContinuityState) *ChapterContinuityState {
	if in == nil {
		return nil
	}
	cp := ChapterContinuityState{
		Location:       strings.TrimSpace(in.Location),
		TimeNote:       strings.TrimSpace(in.TimeNote),
		Summary:        strings.TrimSpace(in.Summary),
		CharacterLooks: cloneStringMap(in.CharacterLooks),
		CharacterState: cloneStringMap(in.CharacterState),
		KeyProps:       cleanStringList(in.KeyProps, 12),
	}
	if cp.Location == "" && cp.TimeNote == "" && cp.Summary == "" && len(cp.CharacterLooks) == 0 && len(cp.CharacterState) == 0 && len(cp.KeyProps) == 0 {
		return nil
	}
	return &cp
}

// findProjectChapterBySegment looks up a NovelProjectChapter by 0-based segment index (or 1-based seq fallback).
func findProjectChapterBySegment(proj *NovelProject, segIdx int) *NovelProjectChapter {
	if proj == nil || segIdx < 0 {
		return nil
	}
	for i := range proj.Chapters {
		ch := &proj.Chapters[i]
		if ch.SegmentIndex != nil && *ch.SegmentIndex == segIdx {
			return ch
		}
	}
	for i := range proj.Chapters {
		ch := &proj.Chapters[i]
		if ch.SegmentIndex == nil && ch.Seq == segIdx+1 {
			return ch
		}
	}
	return nil
}

func resolveLookInCharacter(ch *NovelCharacter, want string) *NovelCharacterLook {
	if ch == nil || len(ch.Looks) == 0 {
		return nil
	}
	w := strings.TrimSpace(want)
	if w == "" {
		return nil
	}
	for i := range ch.Looks {
		if strings.EqualFold(strings.TrimSpace(ch.Looks[i].ID), w) || strings.EqualFold(strings.TrimSpace(ch.Looks[i].Label), w) {
			return &ch.Looks[i]
		}
	}
	return nil
}

// applyChapterLookScheduleToBible enforces a chapter's approved LookAssignments & LookDirectives onto
// an active chapter NovelBible so downstream casting lock and storyboard planning honor the user's
// cross-chapter wardrobe schedule (#373).
func applyChapterLookScheduleToBible(bible *NovelBible, ch *NovelProjectChapter) {
	if bible == nil || ch == nil {
		return
	}
	if len(ch.LookAssignments) > 0 {
		for i := range bible.Characters {
			c := &bible.Characters[i]
			want := strings.TrimSpace(ch.LookAssignments[c.ID])
			if want == "" && strings.TrimSpace(c.Name) != "" {
				want = strings.TrimSpace(ch.LookAssignments[strings.TrimSpace(c.Name)])
			}
			if want == "" {
				for _, al := range c.Aliases {
					if v := strings.TrimSpace(ch.LookAssignments[strings.TrimSpace(al)]); v != "" {
						want = v
						break
					}
				}
			}
			if want == "" {
				continue
			}
			if lk := resolveLookInCharacter(c, want); lk != nil {
				c.ActiveLookID = lk.ID
				if strings.TrimSpace(lk.Appearance) != "" {
					c.Appearance = lk.Appearance
				}
				if len(lk.RefSpecs) > 0 {
					c.RefSpecs = append([]generateItemRef(nil), lk.RefSpecs...)
				}
			}
		}
	}
	if len(ch.LookDirectives) > 0 {
		directives := make([]ChapterLookDirective, 0, len(ch.LookDirectives))
		for _, d := range ch.LookDirectives {
			cp := d
			// Resolve canonical character ID & look IDs where available
			for i := range bible.Characters {
				c := &bible.Characters[i]
				if strings.EqualFold(c.ID, strings.TrimSpace(cp.CharacterID)) || strings.EqualFold(strings.TrimSpace(c.Name), strings.TrimSpace(cp.CharacterName)) {
					cp.CharacterID = c.ID
					if cp.CharacterName == "" {
						cp.CharacterName = c.Name
					}
					if lk := resolveLookInCharacter(c, firstStr(cp.LookID, cp.LookLabel)); lk != nil {
						cp.LookID = lk.ID
						cp.LookLabel = lk.Label
					}
					if cp.SwitchToLookID != "" {
						if slk := resolveLookInCharacter(c, cp.SwitchToLookID); slk != nil {
							cp.SwitchToLookID = slk.ID
						}
					}
					break
				}
			}
			directives = append(directives, cp)
		}
		bible.LookDirectives = directives
	}
}

// ---------- Cross-Chapter Bible & Multi-Look Wardrobe Scheduler DTOs (#373) ----------

type BatchPlanLookProposal struct {
	ID                  string `json:"id"`
	Label               string `json:"label"`
	PeriodTag           string `json:"periodTag,omitempty"`
	Appearance          string `json:"appearance"`
	TriggerChapterIndex int    `json:"triggerChapterIndex"`
	BasisKind           string `json:"basisKind,omitempty"` // explicit(原文明写换装) | semantic(视觉语义隐性换装 #384)
	TriggerQuote        string `json:"triggerQuote,omitempty"`
	Reason              string `json:"reason,omitempty"`
	Approved            bool   `json:"approved"`
}

type BatchPlanCharacter struct {
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	Aliases       []string                `json:"aliases,omitempty"`
	RoleTag       string                  `json:"roleTag,omitempty"`
	Scope         string                  `json:"scope,omitempty"`
	BaseFeatures  string                  `json:"baseFeatures,omitempty"`
	Appearance    string                  `json:"appearance,omitempty"`
	BaseLookLabel string                  `json:"baseLookLabel,omitempty"` // descriptive name for new character's initial look_1 (#408)
	IsExisting    bool                    `json:"isExisting"`
	Approved      bool                    `json:"approved"`
	ExistingLooks []NovelCharacterLook    `json:"existingLooks,omitempty"`
	ProposedLooks []BatchPlanLookProposal `json:"proposedLooks,omitempty"`
}

type BatchPlanProp struct {
	ID                string   `json:"id"`
	MergeIntoID       string   `json:"mergeIntoId,omitempty"`
	Name              string   `json:"name"`
	ReplacedOldName   string   `json:"replacedOldName,omitempty"`
	Aliases           []string `json:"aliases,omitempty"`
	Inscription       string   `json:"inscription,omitempty"`
	RevealedAtSegment *int     `json:"revealedAtSegment,omitempty"`
	Scope             string   `json:"scope,omitempty"`
	Description       string   `json:"description"`
	IsExisting        bool     `json:"isExisting"`
	HasLockedRef      bool     `json:"hasLockedRef,omitempty"`
	RedrawRef         bool     `json:"redrawRef,omitempty"`
	Approved          bool     `json:"approved"`
}

type BatchPlanScene struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Scope       string `json:"scope,omitempty"`
	Description string `json:"description"`
	IsExisting  bool   `json:"isExisting"`
	Approved    bool   `json:"approved"`
}

type BatchPlanChapterSchedule struct {
	SegmentIndex int                    `json:"segmentIndex"`
	ChapterTitle string                 `json:"chapterTitle"`
	Directives   []ChapterLookDirective `json:"directives"`
	PropIDs      []string               `json:"propIds,omitempty"`
	SceneIDs     []string               `json:"sceneIds,omitempty"`
	EndState     ChapterContinuityState `json:"endState"`
}

type BatchPlanContinuityWarning struct {
	SegmentIndex  int    `json:"segmentIndex"`
	ChapterTitle  string `json:"chapterTitle,omitempty"`
	Severity      string `json:"severity,omitempty"` // info | warn
	CharacterName string `json:"characterName,omitempty"`
	Issue         string `json:"issue"`
	Suggestion    string `json:"suggestion,omitempty"`
}

type BatchPlanAnchorInfo struct {
	SegmentIndex int                     `json:"segmentIndex"`
	ChapterTitle string                  `json:"chapterTitle"`
	HasSavedMeta bool                    `json:"hasSavedMeta"`
	EndState     *ChapterContinuityState `json:"endState,omitempty"`
	TailExcerpt  string                  `json:"tailExcerpt,omitempty"`
}

type BatchBiblePlanPayload struct {
	BookID             string                       `json:"bookId"`
	ProjectID          string                       `json:"projectId,omitempty"`
	Title              string                       `json:"title"`
	Genre              string                       `json:"genre,omitempty"`
	EraSpec            string                       `json:"eraSpec,omitempty"`
	WorldSummary       string                       `json:"worldSummary,omitempty"`
	Style              string                       `json:"style,omitempty"`
	SegmentIndices     []int                        `json:"segmentIndices"`
	Anchor             *BatchPlanAnchorInfo         `json:"anchor,omitempty"`
	Characters         []BatchPlanCharacter         `json:"characters"`
	Props              []BatchPlanProp              `json:"props"`
	Scenes             []BatchPlanScene             `json:"scenes"`
	ChapterSchedules   []BatchPlanChapterSchedule   `json:"chapterSchedules"`
	ContinuityWarnings []BatchPlanContinuityWarning `json:"continuityWarnings"`
	Summary            string                       `json:"summary,omitempty"`
}

func (s *Server) findExistingNovelProjectForBook(projectID, bookID, bookTitle string) *NovelProject {
	if pid := strings.TrimSpace(projectID); pid != "" {
		if p, err := s.loadNovelProject(pid); err == nil && p != nil {
			return p
		}
	}
	if s == nil || s.DB == nil {
		return nil
	}
	cleanBID := strings.TrimSpace(bookID)
	bookKey := normalizeBookMatchKey(bookTitle)
	for _, norm := range s.listNovelProjects() {
		if (cleanBID != "" && norm.BookID == cleanBID) || (bookKey != "" && bookTitleMatchesCandidate(bookKey, norm.Title)) {
			return norm
		}
	}
	return nil
}

func (s *Server) ensureNovelProjectForBook(projectID, bookID, bookTitle, narrativePOV, adaptStyle string) *NovelProject {
	if p := s.findExistingNovelProjectForBook(projectID, bookID, bookTitle); p != nil {
		if p.BookID == "" && strings.TrimSpace(bookID) != "" {
			p.BookID = strings.TrimSpace(bookID)
			if saved, err := s.saveNovelProjectDoc(p); err == nil && saved != nil {
				return saved
			}
		}
		return p
	}
	if s == nil || s.DB == nil {
		return nil
	}
	cleanTitle := firstStr(strings.TrimSpace(bookTitle), "未命名连载小说")
	pov := NormalizeNovelPOV(narrativePOV)
	adapt := NormalizeNovelAdaptStyle(adaptStyle)
	proj := &NovelProject{
		Title:        cleanTitle,
		BookID:       strings.TrimSpace(bookID),
		NarrativePOV: pov,
		AdaptStyle:   adapt,
		Vault: NovelBible{
			Title:        cleanTitle,
			NarrativePOV: pov,
		},
	}
	saved, err := s.saveNovelProjectDoc(proj)
	if err != nil {
		return proj
	}
	return saved
}

func formatBatchChapterHeading(segIdx int, title string) string {
	t := strings.TrimSpace(title)
	if t == "" {
		return fmt.Sprintf("第 %d 章", segIdx+1)
	}
	low := strings.ToLower(t)
	if strings.HasPrefix(t, "第") ||
		strings.HasPrefix(t, "前言") ||
		strings.HasPrefix(t, "序") ||
		strings.HasPrefix(t, "楔子") ||
		strings.HasPrefix(t, "引子") ||
		strings.HasPrefix(t, "番外") ||
		strings.HasPrefix(t, "尾声") ||
		strings.HasPrefix(low, "chapter") ||
		strings.HasPrefix(low, "prologue") {
		return t
	}
	return fmt.Sprintf("第 %d 章·%s", segIdx+1, t)
}

func formatDecomposedChapterForBible(segIdx int, title string, ch *NovelProjectChapter, rawText string, compact bool) string {
	var sb strings.Builder
	heading := formatBatchChapterHeading(segIdx, title)
	sb.WriteString(fmt.Sprintf("\n=== 目标章节 [segmentIndex=%d] %s（已完成剧情拆解，请严格只针对以下真实出镜剧情建档） ===\n", segIdx, heading))
	if ch.StoryCore != "" {
		sb.WriteString("【核心主线】" + ch.StoryCore + "\n")
	}
	if ch.PacingReason != "" {
		sb.WriteString("【拆解节奏】" + ch.PacingReason + "\n")
	}
	if len(ch.DecomposedCharacters) > 0 || len(ch.DecomposedProps) > 0 || len(ch.DecomposedScenes) > 0 {
		sb.WriteString("【已确认真实出镜主体（严禁收纳未出镜路人与过场闲景）】")
		var parts []string
		if len(ch.DecomposedCharacters) > 0 {
			parts = append(parts, "角色："+strings.Join(ch.DecomposedCharacters, "、"))
		}
		if len(ch.DecomposedProps) > 0 {
			parts = append(parts, "道具："+strings.Join(ch.DecomposedProps, "、"))
		}
		if len(ch.DecomposedScenes) > 0 {
			parts = append(parts, "场景："+strings.Join(ch.DecomposedScenes, "、"))
		}
		sb.WriteString(strings.Join(parts, " ｜ ") + "\n")
	}
	sb.WriteString(fmt.Sprintf("【已拆解分集大纲（共 %d 集）】\n", len(ch.Episodes)))
	for i, ep := range ch.Episodes {
		sb.WriteString(fmt.Sprintf("- 第%d集《%s》（%d张）", i+1, firstStr(ep.Topic, "未命名分集"), ep.ImageCount))
		if ep.OpeningHook != "" {
			sb.WriteString("｜开场：" + firstNRunes(ep.OpeningHook, 90))
		}
		if ep.Angle != "" {
			sb.WriteString("｜看点：" + firstNRunes(ep.Angle, 90))
		}
		if ep.Payoff != "" {
			sb.WriteString("｜爽点：" + firstNRunes(ep.Payoff, 90))
		}
		if ep.Cliffhanger != "" {
			sb.WriteString("｜卡点：" + firstNRunes(ep.Cliffhanger, 90))
		}
		sb.WriteString("\n")
		if ep.SourceExcerpt != "" {
			exLimit := 260
			if compact {
				exLimit = 140
			}
			sb.WriteString("  原文高光片段：" + firstNRunes(ep.SourceExcerpt, exLimit) + "\n")
		}
	}
	refBudget := 1200
	if compact {
		refBudget = 650
	}
	if ref := sampleChapterForBatchBible(rawText, refBudget); ref != "" {
		sb.WriteString("【原文外貌/服饰/器物佐证摘录（仅用于补全上述出镜主体的外观与换装依据，切勿把未入分集的路人/地点加入圣经）】\n" + ref + "\n")
	}
	return sb.String()
}

// decomposeNovelChapterLightweight runs a fast, focused chapter beat decomposition without
// heavy Bible visual descriptions and persists the result into NovelProject.Chapters (#397).
func (s *Server) decomposeNovelChapterLightweight(
	ctx context.Context,
	meta NovelBookMeta,
	content string,
	proj *NovelProject,
	segIdx int,
	prevHandoff string,
	pov string,
	adaptStyle string,
	direction string,
	modelRef string,
) (*NovelProjectChapter, error) {
	if segIdx < 0 || segIdx >= len(meta.Segments) {
		return nil, bad("章节索引越界")
	}
	seg := meta.Segments[segIdx]
	chTitle := firstStr(strings.TrimSpace(seg.Title), fmt.Sprintf("第 %d 章", segIdx+1))
	sliced := sliceNovelBySegments(meta, content, segIdx, segIdx)
	rawText := strings.TrimSpace(asString(sliced["text"]))
	sliceLabel := firstStr(strings.TrimSpace(asString(sliced["label"])), chTitle)
	startRune, _ := sliced["startRune"].(int)
	endRune, _ := sliced["endRune"].(int)
	runeLen := len([]rune(rawText))
	guidance := analyzeNovelEpisodeStructure(rawText, runeLen)
	sig := computeChapterDecomposeSig(rawText, pov, adaptStyle)

	sysPrompt := `你是顶级长篇连载漫剧【小说章节拆解编剧】。
你的任务是在「设计人物/场景圣经」之前，先对单章小说完成**高凝练分集剧情拆解**，并精确筛出**真正需要入画的出镜角色、核心道具与关键场景**，过滤掉一笔带过的背景路人、闲杂地名与纯心理注水段落。

核心规则：
1. 根据本章剧情体量与高能冲突节点，将本章拆解为合理的漫剧推文分集（通常 1~3 集，完整推进不硬塞废话）。
2. 每集必须写清：topic（爆款分集标题）、openingHook（第一幕抓眼画面）、angle（核心爽点/戏剧看点）、sourceExcerpt（对应原文最核心的 80~200 字高光剧情摘录）、payoff（本集阶段爽点）、cliffhanger（结尾钩子）、imageCount（建议分镜张数 6~10）。
3. 精确列出本拆解分集中**真正需要画出来**的：
   - onStageCharacters：只列在本章分集画面里真实露脸/互动的角色规范名（不要列仅口头提及或无台词背景路人）
   - onStageProps：只列对剧情或画面有视觉辨识度的关键道具（无则空数组）
   - onStageScenes：只列分集画面真正发生的核心场景（合并同类微场景，通常 1~3 个，不要列路过的一句话地名）

严格只输出一个 JSON 对象，不要 Markdown 代码块或任何额外解释：
{
  "storyCore": "一句话概括本章核心戏剧推进（35字内）",
  "pacingReason": "简明说明为什么拆为这几集（40字内）",
  "onStageCharacters": ["主角名", "真实出镜对手/配角名"],
  "onStageProps": ["真正出镜的关键道具名"],
  "onStageScenes": ["真正发生画面的核心场景名"],
  "episodes": [
    {
      "topic": "分集标题",
      "openingHook": "首屏画面钩子",
      "angle": "核心戏剧看点",
      "sourceExcerpt": "对应原文核心高光片段",
      "payoff": "本集阶段爽点",
      "cliffhanger": "结尾卡点悬念",
      "suspense": "长线伏笔（可留空）",
      "imageCount": 8
    }
  ]
}`

	runOnce := func(textBudget int, timeout time.Duration) (string, error) {
		var u strings.Builder
		u.WriteString(fmt.Sprintf("【小说书名】《%s》\n", meta.Title))
		u.WriteString(fmt.Sprintf("【当前拆解章节】第 %d 章：%s（约 %d 字，建议 %d~%d 集）\n", segIdx+1, chTitle, runeLen, guidance.MinEpisodes, guidance.MaxEpisodes))
		if pov != "" {
			u.WriteString("【叙事视角】" + pov + "\n")
		}
		if adaptStyle != "" {
			u.WriteString("【改编风格】" + adaptStyle + "\n")
		}
		if strings.TrimSpace(direction) != "" {
			u.WriteString("【导演额外要求】" + strings.TrimSpace(direction) + "\n")
		}
		if strings.TrimSpace(prevHandoff) != "" {
			u.WriteString("【上章剧情交接】" + firstNRunes(prevHandoff, 320) + "\n")
		}
		u.WriteString("\n【本章原文】\n" + sampleChapterForBatchBible(rawText, textBudget))

		llmCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
			ModelRef:   strings.TrimSpace(modelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     sysPrompt,
			Messages:   []providers.ChatMessage{{Role: "user", Content: u.String()}},
			JSONMode:   true,
		})
		if err != nil {
			if ctx.Err() == context.Canceled {
				return "", ctx.Err()
			}
			if llmCtx.Err() == context.DeadlineExceeded {
				return "", context.DeadlineExceeded
			}
			return "", err
		}
		return strings.TrimSpace(asString(chatRes["text"])), nil
	}

	type parsedDecompose struct {
		StoryCore         string   `json:"storyCore"`
		PacingReason      string   `json:"pacingReason"`
		OnStageCharacters []string `json:"onStageCharacters"`
		OnStageProps      []string `json:"onStageProps"`
		OnStageScenes     []string `json:"onStageScenes"`
		Episodes          []struct {
			Topic         string `json:"topic"`
			Title         string `json:"title"`
			OpeningHook   string `json:"openingHook"`
			Angle         string `json:"angle"`
			SourceExcerpt string `json:"sourceExcerpt"`
			Payoff        string `json:"payoff"`
			Cliffhanger   string `json:"cliffhanger"`
			Suspense      string `json:"suspense"`
			ImageCount    int    `json:"imageCount"`
		} `json:"episodes"`
	}

	var parsed parsedDecompose
	rawReply, err := runOnce(4200, batchBibleCallTimeout)
	if err == nil {
		if jErr := json.Unmarshal([]byte(stripJSONCandidate(rawReply)), &parsed); jErr != nil {
			err = fmt.Errorf("%w: %v", errBatchScanBadJSON, jErr)
		} else if len(parsed.Episodes) == 0 {
			err = fmt.Errorf("%w: 拆解结果缺少 episodes（可能被截断）", errBatchScanBadJSON)
		}
	}
	if err != nil && isRecoverableBatchScanErr(err) && ctx.Err() != context.Canceled {
		// Compact fallback retry for extra-long chapters or slow models (#397)
		parsed = parsedDecompose{}
		rawReply2, err2 := runOnce(2200, batchBibleCompactTimeout)
		if err2 != nil {
			return nil, err2
		}
		if jErr2 := json.Unmarshal([]byte(stripJSONCandidate(rawReply2)), &parsed); jErr2 != nil {
			return nil, bad("第 " + fmt.Sprintf("%d", segIdx+1) + " 章拆解结果 JSON 解析失败，请重试")
		}
	} else if err != nil {
		return nil, err
	}

	episodes := make([]BatchTopicItem, 0, len(parsed.Episodes))
	for i, ep := range parsed.Episodes {
		tp := firstStr(strings.TrimSpace(ep.Topic), strings.TrimSpace(ep.Title))
		if tp == "" {
			continue
		}
		ex := strings.TrimSpace(ep.SourceExcerpt)
		if ex == "" {
			ex = firstNRunes(rawText, 320)
		}
		episodes = append(episodes, BatchTopicItem{
			ID:            "tp_" + newShortID(),
			Index:         len(episodes),
			Topic:         tp,
			SourceLabel:   chTitle,
			OpeningHook:   strings.TrimSpace(ep.OpeningHook),
			Angle:         strings.TrimSpace(ep.Angle),
			SourceExcerpt: ex,
			Payoff:        strings.TrimSpace(ep.Payoff),
			Cliffhanger:   strings.TrimSpace(ep.Cliffhanger),
			Suspense:      strings.TrimSpace(ep.Suspense),
			ImageCount:    clampNovelImageCount(ep.ImageCount, 8),
			Enabled:       true,
			Status:        "pending",
		})
		if i >= 11 {
			break
		}
	}
	if len(episodes) == 0 {
		episodes = append(episodes, BatchTopicItem{
			ID:            "tp_" + newShortID(),
			Index:         0,
			Topic:         chTitle,
			SourceLabel:   chTitle,
			SourceExcerpt: firstNRunes(rawText, 450),
			ImageCount:    8,
			Enabled:       true,
			Status:        "pending",
		})
	}

	segCopy := segIdx
	now := time.Now().UTC().Format(time.RFC3339)
	chSnap := NovelProjectChapter{
		ID:                   fmt.Sprintf("seg_%d", segIdx),
		Seq:                  segIdx + 1,
		SegmentIndex:         &segCopy,
		Title:                chTitle,
		SliceLabel:           sliceLabel,
		StartRune:            startRune,
		EndRune:              endRune,
		EpisodeCount:         len(episodes),
		Status:               "analyzed",
		HandoffSummary:       buildBatchPreviousContext(episodes),
		StoryCore:            strings.TrimSpace(parsed.StoryCore),
		PacingReason:         strings.TrimSpace(parsed.PacingReason),
		Episodes:             episodes,
		DecomposedAt:         now,
		DecomposedTextSig:    sig,
		DecomposedCharacters: cleanStringList(parsed.OnStageCharacters, 36),
		DecomposedProps:      cleanStringList(parsed.OnStageProps, 24),
		DecomposedScenes:     cleanStringList(parsed.OnStageScenes, 24),
		UpdatedAt:            now,
	}
	return &chSnap, nil
}

func tailRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || s == "" {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return strings.TrimSpace(string(rs[len(rs)-max:]))
}

// ensureChaptersDecomposed ensures every segment in segs has a persisted decomposition in proj.Chapters,
// reusing cached decompositions whenever text hasn't changed unless forceRemake is true (#397).
// Multiple uncached chapters are decomposed concurrently (bounded by chapterDecomposeMaxConcurrency)
// and persisted deterministically on the caller goroutine to avoid SQLite write races (#407).
func (s *Server) ensureChaptersDecomposed(
	ctx context.Context,
	meta NovelBookMeta,
	content string,
	proj *NovelProject,
	segs []int,
	forceRemake bool,
	pov string,
	adaptStyle string,
	direction string,
	modelRef string,
) (*NovelProject, []int, []int, error) {
	if proj == nil {
		proj = s.ensureNovelProjectForBook("", meta.ID, meta.Title, pov, adaptStyle)
	}
	reused := []int{}
	newly := []int{}
	knownHandoffs := map[int]string{}

	if proj != nil {
		for i := range proj.Chapters {
			ch := &proj.Chapters[i]
			if ch.SegmentIndex != nil && *ch.SegmentIndex >= 0 && strings.TrimSpace(ch.HandoffSummary) != "" {
				knownHandoffs[*ch.SegmentIndex] = strings.TrimSpace(ch.HandoffSummary)
			}
		}
	}

	type decomposeJob struct {
		segIdx      int
		prevHandoff string
	}
	var jobs []decomposeJob
	for _, segIdx := range segs {
		if ctx.Err() != nil {
			return proj, reused, newly, ctx.Err()
		}
		sliced := sliceNovelBySegments(meta, content, segIdx, segIdx)
		rawText := strings.TrimSpace(asString(sliced["text"]))
		sig := computeChapterDecomposeSig(rawText, pov, adaptStyle)
		if !forceRemake && proj != nil {
			if existing := findProjectChapterBySegment(proj, segIdx); hasValidPersistedDecomposition(existing, sig) {
				reused = append(reused, segIdx)
				if hs := strings.TrimSpace(existing.HandoffSummary); hs != "" {
					knownHandoffs[segIdx] = hs
				}
				continue
			}
		}
		prevHandoff := ""
		if segIdx > 0 {
			if hs := strings.TrimSpace(knownHandoffs[segIdx-1]); hs != "" {
				prevHandoff = hs
			} else if segIdx-1 < len(meta.Segments) {
				prevSliced := sliceNovelBySegments(meta, content, segIdx-1, segIdx-1)
				if prevTail := tailRunes(asString(prevSliced["text"]), 220); prevTail != "" {
					prevHandoff = "（上章结尾摘录）" + prevTail
				}
			}
		}
		jobs = append(jobs, decomposeJob{segIdx: segIdx, prevHandoff: prevHandoff})
	}

	if len(jobs) == 0 {
		return proj, reused, newly, nil
	}

	type decomposeResult struct {
		segIdx int
		snap   *NovelProjectChapter
		err    error
	}
	results := make([]decomposeResult, len(jobs))

	workers := chapterDecomposeMaxConcurrency
	if workers < 1 {
		workers = 1
	}
	if workers > len(jobs) {
		workers = len(jobs)
	}

	if workers == 1 {
		for i, jb := range jobs {
			if ctx.Err() != nil {
				results[i] = decomposeResult{segIdx: jb.segIdx, err: ctx.Err()}
				break
			}
			ph := jb.prevHandoff
			if jb.segIdx > 0 {
				if hs := strings.TrimSpace(knownHandoffs[jb.segIdx-1]); hs != "" {
					ph = hs
				}
			}
			snap, err := s.decomposeNovelChapterLightweight(ctx, meta, content, proj, jb.segIdx, ph, pov, adaptStyle, direction, modelRef)
			results[i] = decomposeResult{segIdx: jb.segIdx, snap: snap, err: err}
			if err != nil {
				break
			}
			if snap != nil && strings.TrimSpace(snap.HandoffSummary) != "" {
				knownHandoffs[jb.segIdx] = strings.TrimSpace(snap.HandoffSummary)
			}
		}
	} else {
		workCtx, cancelWork := context.WithCancel(ctx)
		defer cancelWork()

		jobCh := make(chan int, len(jobs))
		for i := range jobs {
			jobCh <- i
		}
		close(jobCh)

		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobCh {
					if workCtx.Err() != nil {
						return
					}
					jb := jobs[idx]
					snap, err := s.decomposeNovelChapterLightweight(workCtx, meta, content, proj, jb.segIdx, jb.prevHandoff, pov, adaptStyle, direction, modelRef)
					results[idx] = decomposeResult{segIdx: jb.segIdx, snap: snap, err: err}
					if err != nil {
						cancelWork()
						return
					}
				}
			}()
		}
		wg.Wait()
	}

	// Persist all completed snapshots deterministically on the caller goroutine so completed
	// work is never lost even if a sibling chapter failed, and zero DB write races occur (#407).
	var firstErr error
	for _, res := range results {
		if res.snap != nil {
			if proj != nil && proj.ID != "" {
				s.upsertProjectChapterSnapshot(proj.ID, *res.snap)
			}
			newly = append(newly, res.segIdx)
		}
		if res.err != nil && firstErr == nil {
			firstErr = res.err
		}
	}
	if proj != nil && proj.ID != "" && len(newly) > 0 {
		if reloaded, rErr := s.loadNovelProject(proj.ID); rErr == nil && reloaded != nil {
			proj = reloaded
		}
	}
	if firstErr != nil {
		return proj, reused, newly, firstErr
	}
	return proj, reused, newly, nil
}

// POST /api/canvas/novel/chapters/decompose
// Persists lightweight per-chapter dramatic decompositions before Bible design, reusing cached results by default (#397).
func (s *Server) canvasNovelChaptersDecompose(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var req struct {
		BookID         string `json:"bookId"`
		ProjectID      string `json:"projectId"`
		SegmentIndices []int  `json:"segmentIndices"`
		ForceRemake    bool   `json:"forceRemake"`
		NarrativePOV   string `json:"narrativePov"`
		AdaptStyle     string `json:"adaptStyle"`
		Direction      string `json:"direction"`
		ModelRef       string `json:"modelRef"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	bookID := strings.TrimSpace(req.BookID)
	if bookID == "" {
		return nil, bad("缺少 bookId，请先导入或选择小说书源")
	}
	meta, err := loadNovelBookMeta(bookID)
	if err != nil {
		return nil, notFound("未找到小说书源")
	}
	content, err := loadNovelBookContent(bookID)
	if err != nil {
		return nil, bad("读取小说正文失败：" + err.Error())
	}
	seen := map[int]bool{}
	var segs []int
	for _, idx := range req.SegmentIndices {
		if idx >= 0 && idx < len(meta.Segments) && !seen[idx] {
			seen[idx] = true
			segs = append(segs, idx)
		}
	}
	sort.Ints(segs)
	if len(segs) == 0 {
		return nil, bad("请至少选择 1 个有效章节进行拆解")
	}
	if len(segs) > 100 {
		return nil, bad("单次最多拆解 100 章，请分批勾选")
	}
	pov := NormalizeNovelPOV(req.NarrativePOV)
	adapt := NormalizeNovelAdaptStyle(req.AdaptStyle)
	proj := s.ensureNovelProjectForBook(req.ProjectID, bookID, meta.Title, pov, adapt)

	started := time.Now()
	updatedProj, reused, newly, dErr := s.ensureChaptersDecomposed(ctx, meta, content, proj, segs, req.ForceRemake, pov, adapt, req.Direction, req.ModelRef)
	if dErr != nil {
		if ctx.Err() == context.Canceled {
			return nil, bad("已取消章节拆解")
		}
		return nil, dErr
	}
	var chapters []NovelProjectChapter
	if updatedProj != nil {
		for _, segIdx := range segs {
			if ch := findProjectChapterBySegment(updatedProj, segIdx); ch != nil {
				chapters = append(chapters, *ch)
			}
		}
	}
	return map[string]any{
		"project":                 updatedProj,
		"chapters":                chapters,
		"reusedSegments":          reused,
		"newlyDecomposedSegments": newly,
		"elapsedMs":               time.Since(started).Milliseconds(),
	}, nil
}

func lastNRunes(s string, max int) string {
	rs := []rune(strings.TrimSpace(s))
	if max <= 0 || len(rs) <= max {
		return string(rs)
	}
	return "……" + string(rs[len(rs)-max:])
}

func sampleChapterForBatchBible(text string, budget int) string {
	rs := []rune(strings.TrimSpace(text))
	if budget <= 0 || len(rs) <= budget {
		return string(rs)
	}
	head := budget * 45 / 100
	mid := budget * 25 / 100
	tail := budget - head - mid
	midStart := (len(rs) - mid) / 2
	return string(rs[:head]) + "\n……（中段略）……\n" + string(rs[midStart:midStart+mid]) + "\n……（后段略）……\n" + string(rs[len(rs)-tail:])
}

func isTemporaryLLMID(id string) bool {
	low := strings.ToLower(strings.TrimSpace(id))
	return strings.HasPrefix(low, "new_") || strings.HasPrefix(low, "tmp_") || strings.HasPrefix(low, "temp_")
}

func isDescriptivePlaceholderCharacterName(name string) bool {
	n := strings.TrimSpace(name)
	if n == "" {
		return true
	}
	for _, kw := range []string{"神秘", "未知", "陌生", "黑衣人", "蒙面", "路人", "老者", "少年", "女子", "男子", "汉子"} {
		if strings.Contains(n, kw) {
			return true
		}
	}
	return false
}

func namesOrAliasesOverlap(aName string, aAliases []string, bName string, bAliases []string) bool {
	setA := map[string]bool{}
	if n := strings.ToLower(strings.TrimSpace(aName)); n != "" {
		setA[n] = true
	}
	for _, al := range aAliases {
		if s := strings.ToLower(strings.TrimSpace(al)); s != "" {
			setA[s] = true
		}
	}
	if len(setA) == 0 {
		return false
	}
	if n := strings.ToLower(strings.TrimSpace(bName)); n != "" && setA[n] {
		return true
	}
	for _, al := range bAliases {
		if s := strings.ToLower(strings.TrimSpace(al)); s != "" && setA[s] {
			return true
		}
	}
	return false
}

func nextNumericEntitySeq(prefix string, ids []string) int {
	maxN := 0
	lowPref := strings.ToLower(prefix)
	for _, raw := range ids {
		low := strings.ToLower(strings.TrimSpace(raw))
		if !strings.HasPrefix(low, lowPref) {
			continue
		}
		tail := low[len(lowPref):]
		n := 0
		valid := len(tail) > 0
		for i := 0; i < len(tail); i++ {
			if tail[i] < '0' || tail[i] > '9' {
				valid = false
				break
			}
			n = n*10 + int(tail[i]-'0')
		}
		if valid && n > maxN {
			maxN = n
		}
	}
	return maxN + 1
}

// matchVaultCharacter matches by Name/Alias FIRST and only falls back to canonical ID matching
// when names overlap or the existing entry is an unnamed placeholder — preventing LLM ID
// hallucinations (e.g. assigning char_2 to a brand-new character) from hijacking another character (#408).
func matchVaultCharacter(vault *NovelBible, id, name string, aliases []string) *NovelCharacter {
	if vault == nil {
		return nil
	}
	cleanID := strings.TrimSpace(id)
	cleanName := strings.TrimSpace(name)
	for i := range vault.Characters {
		vc := &vault.Characters[i]
		if namesOrAliasesOverlap(vc.Name, vc.Aliases, cleanName, aliases) {
			return vc
		}
	}
	if cleanID != "" && !isTemporaryLLMID(cleanID) {
		for i := range vault.Characters {
			vc := &vault.Characters[i]
			if strings.EqualFold(strings.TrimSpace(vc.ID), cleanID) {
				if cleanName == "" || isDescriptivePlaceholderCharacterName(vc.Name) {
					return vc
				}
			}
		}
	}
	return nil
}

func matchVaultProp(vault *NovelBible, id, name string, aliases []string) *NovelProp {
	if vault == nil {
		return nil
	}
	cleanID := strings.TrimSpace(id)
	cleanName := strings.TrimSpace(name)
	for i := range vault.Props {
		vp := &vault.Props[i]
		if namesOrAliasesOverlap(vp.Name, vp.Aliases, cleanName, aliases) {
			return vp
		}
	}
	if cleanID != "" && !isTemporaryLLMID(cleanID) {
		for i := range vault.Props {
			vp := &vault.Props[i]
			if strings.EqualFold(strings.TrimSpace(vp.ID), cleanID) {
				if cleanName == "" || isDescriptivePlaceholderPropName(vp.Name) {
					return vp
				}
			}
		}
	}
	return nil
}

func matchVaultScene(vault *NovelBible, id, name string) *NovelScene {
	if vault == nil {
		return nil
	}
	cleanID := strings.TrimSpace(id)
	cleanName := strings.TrimSpace(name)
	for i := range vault.Scenes {
		vs := &vault.Scenes[i]
		if cleanName != "" && strings.EqualFold(strings.TrimSpace(vs.Name), cleanName) {
			return vs
		}
	}
	if cleanID != "" && !isTemporaryLLMID(cleanID) && cleanName == "" {
		for i := range vault.Scenes {
			vs := &vault.Scenes[i]
			if strings.EqualFold(strings.TrimSpace(vs.ID), cleanID) {
				return vs
			}
		}
	}
	return nil
}

func cloneNovelBibleDeep(in *NovelBible) *NovelBible {
	if in == nil {
		return &NovelBible{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		cp := *in
		return &cp
	}
	var out NovelBible
	if err := json.Unmarshal(b, &out); err != nil {
		cp := *in
		return &cp
	}
	return &out
}

func cloneBatchBiblePlanDeep(in *BatchBiblePlanPayload) *BatchBiblePlanPayload {
	if in == nil {
		return nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		cp := *in
		return &cp
	}
	var out BatchBiblePlanPayload
	if err := json.Unmarshal(b, &out); err != nil {
		cp := *in
		return &cp
	}
	return &out
}

func batchScopeRank(scope string) int {
	switch normalizeBatchAssetScope(scope, "arc") {
	case "core":
		return 3
	case "arc":
		return 2
	default:
		return 1
	}
}

func strongerBatchScope(a, b string) string {
	na := normalizeBatchAssetScope(a, "arc")
	nb := normalizeBatchAssetScope(b, "arc")
	if batchScopeRank(nb) > batchScopeRank(na) {
		return nb
	}
	return na
}

// overlayPlanOntoVault applies a window plan's newly discovered characters, looks,
// props (including true-name promotions), and scenes onto an in-memory rolling virtual
// vault so subsequent micro-windows reuse canonical IDs and maintain continuity (#395).
func overlayPlanOntoVault(vault *NovelBible, plan *BatchBiblePlanPayload) {
	if vault == nil || plan == nil {
		return
	}
	if vault.Genre == "" && strings.TrimSpace(plan.Genre) != "" {
		vault.Genre = strings.TrimSpace(plan.Genre)
	}
	if vault.EraSpec == "" && strings.TrimSpace(plan.EraSpec) != "" {
		vault.EraSpec = strings.TrimSpace(plan.EraSpec)
	}
	if vault.WorldSummary == "" && strings.TrimSpace(plan.WorldSummary) != "" {
		vault.WorldSummary = strings.TrimSpace(plan.WorldSummary)
	}
	for _, pc := range plan.Characters {
		if strings.TrimSpace(pc.Name) == "" {
			continue
		}
		vc := matchVaultCharacter(vault, pc.ID, pc.Name, pc.Aliases)
		if vc == nil {
			nc := NovelCharacter{
				ID:           firstStr(strings.TrimSpace(pc.ID), fmt.Sprintf("char_%d", len(vault.Characters)+1)),
				Name:         strings.TrimSpace(pc.Name),
				Aliases:      cleanStringList(pc.Aliases, 8),
				RoleTag:      strings.TrimSpace(pc.RoleTag),
				Scope:        normalizeBatchAssetScope(pc.Scope, "arc"),
				BaseFeatures: strings.TrimSpace(pc.BaseFeatures),
				Appearance:   strings.TrimSpace(pc.Appearance),
			}
			if len(pc.ExistingLooks) > 0 {
				nc.Looks = append([]NovelCharacterLook(nil), pc.ExistingLooks...)
			} else if nc.Appearance != "" {
				nc.Looks = []NovelCharacterLook{{
					ID:         "look_1",
					Label:      firstStr(strings.TrimSpace(pc.BaseLookLabel), "默认常态"),
					Appearance: nc.Appearance,
				}}
			}
			vault.Characters = append(vault.Characters, nc)
			vc = &vault.Characters[len(vault.Characters)-1]
		} else {
			vc.Aliases = cleanStringList(append(vc.Aliases, pc.Aliases...), 8)
			vc.Scope = strongerBatchScope(vc.Scope, pc.Scope)
			if vc.RoleTag == "" {
				vc.RoleTag = strings.TrimSpace(pc.RoleTag)
			}
			if vc.BaseFeatures == "" {
				vc.BaseFeatures = strings.TrimSpace(pc.BaseFeatures)
			}
			if vc.Appearance == "" {
				vc.Appearance = strings.TrimSpace(pc.Appearance)
			}
		}
		for _, pl := range pc.ProposedLooks {
			lbl := strings.TrimSpace(pl.Label)
			app := strings.TrimSpace(pl.Appearance)
			if lbl == "" && app == "" {
				continue
			}
			if resolveLookInCharacter(vc, pl.ID) != nil || resolveLookInCharacter(vc, lbl) != nil {
				continue
			}
			lkID := firstStr(strings.TrimSpace(pl.ID), fmt.Sprintf("look_%d", len(vc.Looks)+1))
			vc.Looks = append(vc.Looks, NovelCharacterLook{
				ID:         lkID,
				Label:      firstStr(lbl, lkID),
				PeriodTag:  strings.TrimSpace(pl.PeriodTag),
				Appearance: app,
			})
		}
	}
	for _, pp := range plan.Props {
		if strings.TrimSpace(pp.Name) == "" {
			continue
		}
		lookupID := firstStr(strings.TrimSpace(pp.MergeIntoID), strings.TrimSpace(pp.ID))
		vp := matchVaultProp(vault, lookupID, pp.Name, pp.Aliases)
		if vp == nil {
			var rev *int
			if pp.RevealedAtSegment != nil {
				v := *pp.RevealedAtSegment
				rev = &v
			}
			vault.Props = append(vault.Props, NovelProp{
				ID:                firstStr(strings.TrimSpace(pp.ID), fmt.Sprintf("prop_%d", len(vault.Props)+1)),
				Name:              strings.TrimSpace(pp.Name),
				Aliases:           cleanStringList(pp.Aliases, 8),
				Inscription:       strings.TrimSpace(pp.Inscription),
				RevealedAtSegment: rev,
				Scope:             normalizeBatchAssetScope(pp.Scope, "arc"),
				Description:       strings.TrimSpace(pp.Description),
			})
		} else {
			if strings.TrimSpace(pp.MergeIntoID) != "" && strings.TrimSpace(pp.Name) != "" {
				vp.Aliases = cleanStringList(append(append([]string{vp.Name}, vp.Aliases...), pp.Aliases...), 8)
				vp.Name = strings.TrimSpace(pp.Name)
			} else {
				vp.Aliases = cleanStringList(append(vp.Aliases, pp.Aliases...), 8)
			}
			vp.Scope = strongerBatchScope(vp.Scope, pp.Scope)
			if vp.Description == "" {
				vp.Description = strings.TrimSpace(pp.Description)
			}
			if vp.Inscription == "" {
				vp.Inscription = strings.TrimSpace(pp.Inscription)
			}
			if vp.RevealedAtSegment == nil && pp.RevealedAtSegment != nil {
				v := *pp.RevealedAtSegment
				vp.RevealedAtSegment = &v
			}
		}
	}
	for _, ps := range plan.Scenes {
		if strings.TrimSpace(ps.Name) == "" {
			continue
		}
		vs := matchVaultScene(vault, ps.ID, ps.Name)
		if vs == nil {
			vault.Scenes = append(vault.Scenes, NovelScene{
				ID:          firstStr(strings.TrimSpace(ps.ID), fmt.Sprintf("scene_%d", len(vault.Scenes)+1)),
				Name:        strings.TrimSpace(ps.Name),
				Scope:       normalizeBatchAssetScope(ps.Scope, "arc"),
				Description: strings.TrimSpace(ps.Description),
			})
		} else {
			vs.Scope = strongerBatchScope(vs.Scope, ps.Scope)
			if vs.Description == "" {
				vs.Description = strings.TrimSpace(ps.Description)
			}
		}
	}
}

func matchPlanCharacter(list []BatchPlanCharacter, id, name string, aliases []string) int {
	cleanID := strings.TrimSpace(id)
	cleanName := strings.TrimSpace(name)
	for i := range list {
		if namesOrAliasesOverlap(list[i].Name, list[i].Aliases, cleanName, aliases) {
			return i
		}
	}
	if cleanID != "" && !isTemporaryLLMID(cleanID) {
		for i := range list {
			if strings.EqualFold(strings.TrimSpace(list[i].ID), cleanID) {
				if cleanName == "" || isDescriptivePlaceholderCharacterName(list[i].Name) {
					return i
				}
			}
		}
	}
	return -1
}

func matchPlanProp(list []BatchPlanProp, id, mergeIntoID, name string, aliases []string) int {
	cleanName := strings.TrimSpace(name)
	for i := range list {
		if namesOrAliasesOverlap(list[i].Name, list[i].Aliases, cleanName, aliases) {
			return i
		}
	}
	// Explicit mergeIntoID promotion takes precedence over placeholder name differences.
	if mID := strings.TrimSpace(mergeIntoID); mID != "" && !isTemporaryLLMID(mID) {
		for i := range list {
			if strings.EqualFold(strings.TrimSpace(list[i].ID), mID) || strings.EqualFold(strings.TrimSpace(list[i].MergeIntoID), mID) {
				return i
			}
		}
	}
	if cleanID := strings.TrimSpace(id); cleanID != "" && !isTemporaryLLMID(cleanID) {
		for i := range list {
			if strings.EqualFold(strings.TrimSpace(list[i].ID), cleanID) {
				if cleanName == "" || isDescriptivePlaceholderPropName(list[i].Name) {
					return i
				}
			}
		}
	}
	return -1
}

func matchPlanScene(list []BatchPlanScene, id, name string) int {
	cleanID := strings.TrimSpace(id)
	cleanName := strings.TrimSpace(name)
	for i := range list {
		if cleanName != "" && strings.EqualFold(strings.TrimSpace(list[i].Name), cleanName) {
			return i
		}
	}
	if cleanID != "" && !isTemporaryLLMID(cleanID) && cleanName == "" {
		for i := range list {
			if strings.EqualFold(strings.TrimSpace(list[i].ID), cleanID) {
				return i
			}
		}
	}
	return -1
}

// mergeBatchBiblePlans folds a micro-window plan (src) into the accumulated multi-chapter
// plan (dst), keeping IsExisting / ExistingLooks strictly faithful to the real saved origVault
// while deduplicating characters, proposed looks, props, scenes, schedules, and warnings (#395).
func mergeBatchBiblePlans(dst *BatchBiblePlanPayload, src *BatchBiblePlanPayload, origVault *NovelBible) {
	if dst == nil || src == nil {
		return
	}
	if dst.BookID == "" {
		dst.BookID = src.BookID
	}
	if dst.ProjectID == "" {
		dst.ProjectID = src.ProjectID
	}
	if dst.Title == "" {
		dst.Title = src.Title
	}
	if dst.Genre == "" {
		dst.Genre = src.Genre
	}
	if dst.EraSpec == "" {
		dst.EraSpec = src.EraSpec
	}
	if dst.WorldSummary == "" {
		dst.WorldSummary = src.WorldSummary
	}
	if dst.Style == "" {
		dst.Style = src.Style
	}
	segSet := map[int]bool{}
	for _, s := range dst.SegmentIndices {
		segSet[s] = true
	}
	for _, s := range src.SegmentIndices {
		segSet[s] = true
	}
	mergedSegs := make([]int, 0, len(segSet))
	for s := range segSet {
		mergedSegs = append(mergedSegs, s)
	}
	sort.Ints(mergedSegs)
	dst.SegmentIndices = mergedSegs

	// Never let an internal rolling chapter (inside dst.SegmentIndices) masquerade as the external anchor (#408).
	if dst.Anchor != nil && segSet[dst.Anchor.SegmentIndex] {
		dst.Anchor = nil
	}
	if dst.Anchor == nil && src.Anchor != nil && !segSet[src.Anchor.SegmentIndex] {
		cp := *src.Anchor
		cp.EndState = cloneChapterContinuityState(src.Anchor.EndState)
		dst.Anchor = &cp
	}

	charRemap := map[string]string{}
	lookRemap := map[string]string{}

	usedCharIDs := map[string]bool{}
	allCharIDs := make([]string, 0, len(dst.Characters))
	for _, dc := range dst.Characters {
		usedCharIDs[strings.ToLower(strings.TrimSpace(dc.ID))] = true
		allCharIDs = append(allCharIDs, dc.ID)
	}
	if origVault != nil {
		for _, oc := range origVault.Characters {
			usedCharIDs[strings.ToLower(strings.TrimSpace(oc.ID))] = true
			allCharIDs = append(allCharIDs, oc.ID)
		}
	}
	nextCharN := nextNumericEntitySeq("char_", allCharIDs)

	for _, sc := range src.Characters {
		if strings.TrimSpace(sc.Name) == "" {
			continue
		}
		idx := matchPlanCharacter(dst.Characters, sc.ID, sc.Name, sc.Aliases)
		if idx < 0 {
			nc := sc
			// Ground IsExisting / ExistingLooks strictly against the real saved origVault
			origMatch := matchVaultCharacter(origVault, sc.ID, sc.Name, sc.Aliases)
			if origMatch != nil {
				nc.IsExisting = true
				nc.ID = origMatch.ID
				nc.ExistingLooks = append([]NovelCharacterLook(nil), origMatch.Looks...)
			} else {
				nc.IsExisting = false
				nc.ExistingLooks = nil
				if nc.ID == "" || isTemporaryLLMID(nc.ID) || usedCharIDs[strings.ToLower(strings.TrimSpace(nc.ID))] {
					for usedCharIDs[fmt.Sprintf("char_%d", nextCharN)] {
						nextCharN++
					}
					nc.ID = fmt.Sprintf("char_%d", nextCharN)
					nextCharN++
				}
			}
			usedCharIDs[strings.ToLower(strings.TrimSpace(nc.ID))] = true
			dst.Characters = append(dst.Characters, nc)
			if sc.ID != "" && !strings.EqualFold(sc.ID, nc.ID) {
				charRemap[strings.ToLower(sc.ID)] = nc.ID
			}
			continue
		}

		dc := &dst.Characters[idx]
		if sc.ID != "" && !strings.EqualFold(sc.ID, dc.ID) {
			charRemap[strings.ToLower(sc.ID)] = dc.ID
		}
		if !strings.EqualFold(strings.TrimSpace(sc.Name), strings.TrimSpace(dc.Name)) {
			dc.Aliases = cleanStringList(append(dc.Aliases, sc.Name), 8)
		}
		dc.Aliases = cleanStringList(append(dc.Aliases, sc.Aliases...), 8)
		dc.Scope = strongerBatchScope(dc.Scope, sc.Scope)
		if dc.RoleTag == "" {
			dc.RoleTag = sc.RoleTag
		}
		if dc.BaseFeatures == "" {
			dc.BaseFeatures = sc.BaseFeatures
		}
		if dc.Appearance == "" {
			dc.Appearance = sc.Appearance
		}
		if dc.BaseLookLabel == "" && sc.BaseLookLabel != "" {
			dc.BaseLookLabel = sc.BaseLookLabel
		}

		existingIDs := map[string]bool{}
		existingLabels := map[string]string{}
		if !dc.IsExisting && strings.TrimSpace(dc.BaseLookLabel) != "" {
			existingIDs["look_1"] = true
			existingLabels[strings.ToLower(strings.TrimSpace(dc.BaseLookLabel))] = "look_1"
		}
		for _, el := range dc.ExistingLooks {
			existingIDs[strings.ToLower(el.ID)] = true
			existingLabels[strings.ToLower(strings.TrimSpace(el.Label))] = el.ID
		}
		for _, pl := range dc.ProposedLooks {
			existingIDs[strings.ToLower(pl.ID)] = true
			existingLabels[strings.ToLower(strings.TrimSpace(pl.Label))] = pl.ID
		}
		nextNum := len(dc.ExistingLooks) + len(dc.ProposedLooks) + 1
		if !dc.IsExisting && nextNum < 2 {
			nextNum = 2
		}
		for _, pl := range sc.ProposedLooks {
			lblKey := strings.ToLower(strings.TrimSpace(pl.Label))
			if lblKey != "" {
				if mappedID, dup := existingLabels[lblKey]; dup {
					if pl.ID != "" {
						lookRemap[dc.ID+"::"+strings.ToLower(pl.ID)] = mappedID
					}
					continue
				}
			}
			if pl.ID != "" && existingIDs[strings.ToLower(pl.ID)] {
				newID := fmt.Sprintf("look_%d", nextNum)
				for existingIDs[strings.ToLower(newID)] {
					nextNum++
					newID = fmt.Sprintf("look_%d", nextNum)
				}
				nextNum++
				lookRemap[dc.ID+"::"+strings.ToLower(pl.ID)] = newID
				pl.ID = newID
			} else if pl.ID == "" {
				pl.ID = fmt.Sprintf("look_%d", nextNum)
				nextNum++
			}
			existingIDs[strings.ToLower(pl.ID)] = true
			if lblKey != "" {
				existingLabels[lblKey] = pl.ID
			}
			dc.ProposedLooks = append(dc.ProposedLooks, pl)
		}
	}

	propRemap := map[string]string{}
	usedPropIDs := map[string]bool{}
	allPropIDs := make([]string, 0, len(dst.Props))
	for _, dp := range dst.Props {
		usedPropIDs[strings.ToLower(strings.TrimSpace(dp.ID))] = true
		allPropIDs = append(allPropIDs, dp.ID)
	}
	if origVault != nil {
		for _, op := range origVault.Props {
			usedPropIDs[strings.ToLower(strings.TrimSpace(op.ID))] = true
			allPropIDs = append(allPropIDs, op.ID)
		}
	}
	nextPropN := nextNumericEntitySeq("prop_", allPropIDs)

	for _, sp := range src.Props {
		if strings.TrimSpace(sp.Name) == "" {
			continue
		}
		idx := matchPlanProp(dst.Props, sp.ID, sp.MergeIntoID, sp.Name, sp.Aliases)
		if idx < 0 {
			np := sp
			origMatch := matchVaultProp(origVault, firstStr(sp.MergeIntoID, sp.ID), sp.Name, sp.Aliases)
			if origMatch != nil {
				np.IsExisting = true
				np.ID = origMatch.ID
				np.HasLockedRef = len(origMatch.RefSpecs) > 0
			} else {
				np.IsExisting = false
				np.HasLockedRef = false
				if np.ID == "" || isTemporaryLLMID(np.ID) || usedPropIDs[strings.ToLower(strings.TrimSpace(np.ID))] {
					for usedPropIDs[fmt.Sprintf("prop_%d", nextPropN)] {
						nextPropN++
					}
					np.ID = fmt.Sprintf("prop_%d", nextPropN)
					nextPropN++
				}
			}
			usedPropIDs[strings.ToLower(strings.TrimSpace(np.ID))] = true
			dst.Props = append(dst.Props, np)
			if sp.ID != "" && !strings.EqualFold(sp.ID, np.ID) {
				propRemap[strings.ToLower(strings.TrimSpace(sp.ID))] = np.ID
			}
			continue
		}
		dp := &dst.Props[idx]
		if sp.ID != "" && !strings.EqualFold(sp.ID, dp.ID) {
			propRemap[strings.ToLower(strings.TrimSpace(sp.ID))] = dp.ID
		}
		dp.Aliases = cleanStringList(append(dp.Aliases, sp.Aliases...), 8)
		dp.Scope = strongerBatchScope(dp.Scope, sp.Scope)
		if sp.MergeIntoID != "" || (isDescriptivePlaceholderPropName(dp.Name) && !isDescriptivePlaceholderPropName(sp.Name)) {
			if dp.ReplacedOldName == "" && !strings.EqualFold(dp.Name, sp.Name) {
				dp.ReplacedOldName = dp.Name
			}
			if dp.MergeIntoID == "" {
				dp.MergeIntoID = sp.MergeIntoID
			}
			dp.Aliases = cleanStringList(append([]string{dp.Name}, dp.Aliases...), 8)
			dp.Name = sp.Name
		}
		if dp.Description == "" {
			dp.Description = sp.Description
		}
		if dp.Inscription == "" {
			dp.Inscription = sp.Inscription
		}
		if dp.RevealedAtSegment == nil && sp.RevealedAtSegment != nil {
			v := *sp.RevealedAtSegment
			dp.RevealedAtSegment = &v
		}
		if sp.RedrawRef {
			dp.RedrawRef = true
		}
	}

	sceneRemap := map[string]string{}
	usedSceneIDs := map[string]bool{}
	allSceneIDs := make([]string, 0, len(dst.Scenes))
	for _, ds := range dst.Scenes {
		usedSceneIDs[strings.ToLower(strings.TrimSpace(ds.ID))] = true
		allSceneIDs = append(allSceneIDs, ds.ID)
	}
	if origVault != nil {
		for _, os := range origVault.Scenes {
			usedSceneIDs[strings.ToLower(strings.TrimSpace(os.ID))] = true
			allSceneIDs = append(allSceneIDs, os.ID)
		}
	}
	nextSceneN := nextNumericEntitySeq("scene_", allSceneIDs)

	for _, ss := range src.Scenes {
		if strings.TrimSpace(ss.Name) == "" {
			continue
		}
		idx := matchPlanScene(dst.Scenes, ss.ID, ss.Name)
		if idx < 0 {
			ns := ss
			if origMatch := matchVaultScene(origVault, ss.ID, ss.Name); origMatch != nil {
				ns.IsExisting = true
				ns.ID = origMatch.ID
			} else {
				ns.IsExisting = false
				if ns.ID == "" || isTemporaryLLMID(ns.ID) || usedSceneIDs[strings.ToLower(strings.TrimSpace(ns.ID))] {
					for usedSceneIDs[fmt.Sprintf("scene_%d", nextSceneN)] {
						nextSceneN++
					}
					ns.ID = fmt.Sprintf("scene_%d", nextSceneN)
					nextSceneN++
				}
			}
			usedSceneIDs[strings.ToLower(strings.TrimSpace(ns.ID))] = true
			dst.Scenes = append(dst.Scenes, ns)
			if ss.ID != "" && !strings.EqualFold(ss.ID, ns.ID) {
				sceneRemap[strings.ToLower(strings.TrimSpace(ss.ID))] = ns.ID
			}
			continue
		}
		ds := &dst.Scenes[idx]
		if ss.ID != "" && !strings.EqualFold(ss.ID, ds.ID) {
			sceneRemap[strings.ToLower(strings.TrimSpace(ss.ID))] = ds.ID
		}
		ds.Scope = strongerBatchScope(ds.Scope, ss.Scope)
		if ds.Description == "" {
			ds.Description = ss.Description
		}
	}

	canonPropByKey := map[string]string{}
	for _, dp := range dst.Props {
		canonPropByKey[strings.ToLower(strings.TrimSpace(dp.ID))] = dp.ID
		canonPropByKey[strings.ToLower(strings.TrimSpace(dp.Name))] = dp.ID
		for _, al := range dp.Aliases {
			if k := strings.ToLower(strings.TrimSpace(al)); k != "" {
				canonPropByKey[k] = dp.ID
			}
		}
	}
	canonSceneByKey := map[string]string{}
	for _, ds := range dst.Scenes {
		canonSceneByKey[strings.ToLower(strings.TrimSpace(ds.ID))] = ds.ID
		canonSceneByKey[strings.ToLower(strings.TrimSpace(ds.Name))] = ds.ID
	}

	// Build canonical character lookup (by ID, canonical name, or alias) to eliminate alias drift
	// such as "三叔" vs "韩胖子" across chapter schedules, endState, and warnings (#408).
	canonCharByID := map[string]BatchPlanCharacter{}
	canonCharByName := map[string]BatchPlanCharacter{}
	for _, dc := range dst.Characters {
		canonCharByID[strings.ToLower(strings.TrimSpace(dc.ID))] = dc
		canonCharByName[strings.ToLower(strings.TrimSpace(dc.Name))] = dc
		for _, al := range dc.Aliases {
			if k := strings.ToLower(strings.TrimSpace(al)); k != "" {
				canonCharByName[k] = dc
			}
		}
	}
	resolveCanonChar := func(id, name string) (BatchPlanCharacter, bool) {
		if c, ok := canonCharByName[strings.ToLower(strings.TrimSpace(name))]; ok {
			return c, true
		}
		if c, ok := canonCharByID[strings.ToLower(strings.TrimSpace(id))]; ok {
			return c, true
		}
		return BatchPlanCharacter{}, false
	}

	schedMap := map[int]BatchPlanChapterSchedule{}
	for _, cs := range dst.ChapterSchedules {
		schedMap[cs.SegmentIndex] = cs
	}
	for _, cs := range src.ChapterSchedules {
		cp := cs
		if len(cp.Directives) > 0 {
			norm := make([]ChapterLookDirective, len(cp.Directives))
			for i, d := range cp.Directives {
				if mapped := charRemap[strings.ToLower(strings.TrimSpace(d.CharacterID))]; mapped != "" {
					d.CharacterID = mapped
				}
				if cc, ok := resolveCanonChar(d.CharacterID, d.CharacterName); ok {
					d.CharacterID = cc.ID
					d.CharacterName = cc.Name
				}
				if mapped := lookRemap[d.CharacterID+"::"+strings.ToLower(strings.TrimSpace(d.LookID))]; mapped != "" {
					d.LookID = mapped
				}
				if mapped := lookRemap[d.CharacterID+"::"+strings.ToLower(strings.TrimSpace(d.SwitchToLookID))]; mapped != "" {
					d.SwitchToLookID = mapped
				}
				norm[i] = d
			}
			cp.Directives = norm
		}
		if len(cp.EndState.CharacterLooks) > 0 {
			normLooks := make(map[string]string, len(cp.EndState.CharacterLooks))
			for rawName, rawVal := range cp.EndState.CharacterLooks {
				cKey := strings.TrimSpace(rawName)
				cid := ""
				if cc, ok := resolveCanonChar("", cKey); ok {
					cKey = cc.Name
					cid = cc.ID
				}
				val := strings.TrimSpace(rawVal)
				if cid != "" && val != "" {
					if lkID, lkLbl, hasColon := strings.Cut(val, ":"); hasColon {
						if mapped := lookRemap[cid+"::"+strings.ToLower(strings.TrimSpace(lkID))]; mapped != "" {
							val = mapped + ":" + strings.TrimSpace(lkLbl)
						}
					} else if mapped := lookRemap[cid+"::"+strings.ToLower(val)]; mapped != "" {
						val = mapped
					}
				}
				normLooks[cKey] = val
			}
			cp.EndState.CharacterLooks = normLooks
		}
		if len(cp.EndState.CharacterState) > 0 {
			normSt := make(map[string]string, len(cp.EndState.CharacterState))
			for rawName, rawVal := range cp.EndState.CharacterState {
				cKey := strings.TrimSpace(rawName)
				if cc, ok := resolveCanonChar("", cKey); ok {
					cKey = cc.Name
				}
				normSt[cKey] = rawVal
			}
			cp.EndState.CharacterState = normSt
		}
		if len(cp.PropIDs) > 0 {
			seenP := map[string]bool{}
			normP := make([]string, 0, len(cp.PropIDs))
			for _, rawPID := range cp.PropIDs {
				k := strings.ToLower(strings.TrimSpace(rawPID))
				if k == "" {
					continue
				}
				resolved := strings.TrimSpace(rawPID)
				if mapped := propRemap[k]; mapped != "" {
					resolved = mapped
				} else if mapped := canonPropByKey[k]; mapped != "" {
					resolved = mapped
				}
				if resolved != "" && !seenP[resolved] {
					seenP[resolved] = true
					normP = append(normP, resolved)
				}
			}
			cp.PropIDs = normP
		}
		if len(cp.SceneIDs) > 0 {
			seenS := map[string]bool{}
			normS := make([]string, 0, len(cp.SceneIDs))
			for _, rawSID := range cp.SceneIDs {
				k := strings.ToLower(strings.TrimSpace(rawSID))
				if k == "" {
					continue
				}
				resolved := strings.TrimSpace(rawSID)
				if mapped := sceneRemap[k]; mapped != "" {
					resolved = mapped
				} else if mapped := canonSceneByKey[k]; mapped != "" {
					resolved = mapped
				}
				if resolved != "" && !seenS[resolved] {
					seenS[resolved] = true
					normS = append(normS, resolved)
				}
			}
			cp.SceneIDs = normS
		}
		schedMap[cp.SegmentIndex] = cp
	}
	mergedScheds := make([]BatchPlanChapterSchedule, 0, len(schedMap))
	for _, segIdx := range dst.SegmentIndices {
		if cs, ok := schedMap[segIdx]; ok {
			mergedScheds = append(mergedScheds, cs)
		}
	}
	dst.ChapterSchedules = mergedScheds

	warnSeen := map[string]bool{}
	for _, w := range dst.ContinuityWarnings {
		warnSeen[fmt.Sprintf("%d|%s|%s", w.SegmentIndex, strings.ToLower(w.CharacterName), strings.TrimSpace(w.Issue))] = true
	}
	for _, w := range src.ContinuityWarnings {
		if cc, ok := resolveCanonChar("", w.CharacterName); ok {
			w.CharacterName = cc.Name
		}
		key := fmt.Sprintf("%d|%s|%s", w.SegmentIndex, strings.ToLower(w.CharacterName), strings.TrimSpace(w.Issue))
		if !warnSeen[key] {
			warnSeen[key] = true
			dst.ContinuityWarnings = append(dst.ContinuityWarnings, w)
		}
	}

	if srcSum := strings.TrimSpace(src.Summary); srcSum != "" {
		if dst.Summary == "" {
			dst.Summary = srcSum
		} else {
			totalLooks := 0
			for _, c := range dst.Characters {
				totalLooks += len(c.ProposedLooks)
			}
			dst.Summary = fmt.Sprintf("已完成 %d 章滚动跨章设定：%d 角色（%d 套新造型建议）、%d 道具、%d 场景。", len(dst.SegmentIndices), len(dst.Characters), totalLooks, len(dst.Props), len(dst.Scenes))
		}
	}
}

func isRecoverableBatchScanErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errBatchScanBadJSON) {
		return true
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{
		"deadline exceeded",
		"timeout",
		"timed out",
		"超时",
		"context_length",
		"maximum context",
		"too long",
		"token limit",
		"max_tokens",
		"unexpected end of json",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func buildAnchorPromptBlock(meta NovelBookMeta, content string, proj *NovelProject, anchorIdx int, overrideEndState *ChapterContinuityState, tailBudget int) (*BatchPlanAnchorInfo, string) {
	if anchorIdx < 0 || anchorIdx >= len(meta.Segments) {
		return nil, ""
	}
	if tailBudget <= 0 {
		tailBudget = 900
	}
	aSeg := meta.Segments[anchorIdx]
	aSlice := sliceNovelBySegments(meta, content, anchorIdx, anchorIdx)
	aRaw := strings.TrimSpace(asString(aSlice["text"]))
	tail := lastNRunes(aRaw, tailBudget)
	anchorInfo := &BatchPlanAnchorInfo{
		SegmentIndex: anchorIdx,
		ChapterTitle: firstStr(aSeg.Title, fmt.Sprintf("第 %d 章", anchorIdx+1)),
		TailExcerpt:  lastNRunes(aRaw, 320),
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("【只读衔接锚点：%s（严禁修改此章已锁定的资产与造型，仅作衔接校对基准）】\n", formatBatchChapterHeading(anchorIdx, anchorInfo.ChapterTitle)))

	var endState *ChapterContinuityState
	var handoffSummary string
	var fallbackLooks []string
	if overrideEndState != nil {
		anchorInfo.HasSavedMeta = true
		endState = cloneChapterContinuityState(overrideEndState)
	} else if proj != nil {
		if aCh := findProjectChapterBySegment(proj, anchorIdx); aCh != nil {
			anchorInfo.HasSavedMeta = true
			if aCh.EndState != nil {
				endState = cloneChapterContinuityState(aCh.EndState)
			} else if aCh.ChapterBible != nil && len(aCh.ChapterBible.Characters) > 0 {
				for _, c := range aCh.ChapterBible.Characters {
					if lk := c.ActiveLook(); lk != nil {
						fallbackLooks = append(fallbackLooks, fmt.Sprintf("%s=%s:%s", c.Name, lk.ID, lk.Label))
					}
				}
			}
			handoffSummary = aCh.HandoffSummary
		}
	}
	if endState != nil {
		anchorInfo.EndState = endState
		if endState.Location != "" {
			sb.WriteString("- 章末地点：" + endState.Location + "\n")
		}
		if endState.TimeNote != "" {
			sb.WriteString("- 章末时间节点：" + endState.TimeNote + "\n")
		}
		if endState.Summary != "" {
			sb.WriteString("- 章末衔接概要：" + endState.Summary + "\n")
		}
		if len(endState.CharacterLooks) > 0 {
			var pairs []string
			for k, v := range endState.CharacterLooks {
				pairs = append(pairs, k+"="+v)
			}
			sort.Strings(pairs)
			sb.WriteString("- 章末角色穿着造型：" + strings.Join(pairs, "；") + "\n")
		}
		if len(endState.CharacterState) > 0 {
			var pairs []string
			for k, v := range endState.CharacterState {
				pairs = append(pairs, k+"("+v+")")
			}
			sort.Strings(pairs)
			sb.WriteString("- 章末角色状态/伤势：" + strings.Join(pairs, "；") + "\n")
		}
		if len(endState.KeyProps) > 0 {
			sb.WriteString("- 章末随身关键道具：" + strings.Join(endState.KeyProps, "、") + "\n")
		}
	} else if len(fallbackLooks) > 0 {
		sb.WriteString("- 前章圣经激活造型：" + strings.Join(fallbackLooks, "；") + "\n")
	}
	if handoffSummary != "" {
		sb.WriteString("- 前章剧情交接：" + firstNRunes(handoffSummary, 400) + "\n")
	}
	if tail != "" {
		sb.WriteString("- 前章结尾原文摘录：\n" + tail + "\n")
	}
	return anchorInfo, sb.String()
}

type batchScanEnv struct {
	bookID     string
	meta       NovelBookMeta
	content    string
	proj       *NovelProject
	modelRef   string
	sysPrompt  string
	userPrompt string
}

// POST /api/canvas/novel/bible/batch-plan
// Scans any number of chapters using a rolling micro-window fold (<=2 chapters per LLM call)
// with virtual vault propagation and automatic adaptive bisection on timeout/truncation (#373, #395).
func (s *Server) canvasNovelBibleBatchPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var req struct {
		BookID             string                 `json:"bookId"`
		ProjectID          string                 `json:"projectId"`
		SegmentIndices     []int                  `json:"segmentIndices"`
		AnchorSegmentIndex *int                   `json:"anchorSegmentIndex"` // nil = auto (min-1 if >0); -1 = disable anchor
		CarryPlan          *BatchBiblePlanPayload `json:"carryPlan,omitempty"`
		EnsureDecomposed   *bool                  `json:"ensureDecomposed,omitempty"` // default true: decompose chapters before Bible design (#397)
		ForceDecompose     bool                   `json:"forceDecompose,omitempty"`
		NarrativePOV       string                 `json:"narrativePov,omitempty"`
		AdaptStyle         string                 `json:"adaptStyle,omitempty"`
		Direction          string                 `json:"direction,omitempty"`
		UserPrompt         string                 `json:"userPrompt,omitempty"` // optional user planning/wardrobe instruction (#411)
		ModelRef           string                 `json:"modelRef"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	bookID := strings.TrimSpace(req.BookID)
	if bookID == "" {
		return nil, bad("缺少 bookId，请先在节点 1 载入小说书源")
	}
	meta, err := loadNovelBookMeta(bookID)
	if err != nil {
		return nil, notFound("未找到小说书源")
	}
	content, err := loadNovelBookContent(bookID)
	if err != nil {
		return nil, bad("读取小说正文失败：" + err.Error())
	}

	seen := map[int]bool{}
	var segs []int
	for _, idx := range req.SegmentIndices {
		if idx >= 0 && idx < len(meta.Segments) && !seen[idx] {
			seen[idx] = true
			segs = append(segs, idx)
		}
	}
	sort.Ints(segs)
	if len(segs) == 0 {
		return nil, bad("请至少选择 1 个有效章节进行跨章圣经与造型规划")
	}
	if len(segs) > 100 {
		return nil, bad("单次跨章规划最多支持 100 章，请分批勾选")
	}

	// Determine initial Read-Only Continuity Anchor chapter (never overwritten by target window!)
	anchorIdx := -1
	if req.AnchorSegmentIndex != nil {
		if *req.AnchorSegmentIndex >= 0 && *req.AnchorSegmentIndex < len(meta.Segments) && !seen[*req.AnchorSegmentIndex] {
			anchorIdx = *req.AnchorSegmentIndex
		}
	} else if segs[0] > 0 {
		anchorIdx = segs[0] - 1
	}

	proj := s.findExistingNovelProjectForBook(req.ProjectID, bookID, meta.Title)
	ensureDecomp := true
	if req.EnsureDecomposed != nil {
		ensureDecomp = *req.EnsureDecomposed
	}
	var reusedDecompSegs []int
	var newlyDecompSegs []int
	if ensureDecomp {
		pov := NormalizeNovelPOV(firstStr(req.NarrativePOV, func() string {
			if proj != nil {
				return proj.NarrativePOV
			}
			return ""
		}()))
		adapt := NormalizeNovelAdaptStyle(firstStr(req.AdaptStyle, func() string {
			if proj != nil {
				return proj.AdaptStyle
			}
			return ""
		}()))
		if proj == nil {
			proj = s.ensureNovelProjectForBook(req.ProjectID, bookID, meta.Title, pov, adapt)
		}
		var dErr error
		proj, reusedDecompSegs, newlyDecompSegs, dErr = s.ensureChaptersDecomposed(ctx, meta, content, proj, segs, req.ForceDecompose, pov, adapt, firstStr(strings.TrimSpace(req.Direction), strings.TrimSpace(req.UserPrompt)), req.ModelRef)
		if dErr != nil {
			if ctx.Err() == context.Canceled {
				return nil, bad("已取消跨章圣经扫描")
			}
			return nil, dErr
		}
	}
	var origVault *NovelBible
	if proj != nil {
		s.backfillHistoricalVoicesIntoBible(bookID, meta.Title, &proj.Vault)
		origVault = &proj.Vault
	}
	rollingVault := cloneNovelBibleDeep(origVault)

	var mergedPlan *BatchBiblePlanPayload
	var rollingEndState *ChapterContinuityState
	if req.CarryPlan != nil {
		mergedPlan = cloneBatchBiblePlanDeep(req.CarryPlan)
		overlayPlanOntoVault(rollingVault, mergedPlan)
		if anchorIdx >= 0 {
			for i := len(mergedPlan.ChapterSchedules) - 1; i >= 0; i-- {
				if mergedPlan.ChapterSchedules[i].SegmentIndex == anchorIdx {
					rollingEndState = cloneChapterContinuityState(&mergedPlan.ChapterSchedules[i].EndState)
					break
				}
			}
		}
	}

	sysPrompt := `你是顶级长篇连载动画/漫剧总设定师兼场记服化总监（Script Supervisor & Character Wardrobe Director）。
你的任务是一次性通读多章小说原文，结合「全书已有资产总库」和可选的「前章只读衔接锚点」，产出**跨章联合设定圣经提案 + 角色多造型调度表 + 衔接校对告警**。

核心设计原则（极其重要）：
0. **严格基于拆解结果建档、拒绝无关路人与闲杂场景（最高优先级）**：若目标章节附带了【已拆解分集大纲】与【已确认真实出镜主体】，你**必须只为真实进入分集画面的角色、核心道具与关键场景建档及设计造型**；原文摘录仅用于核对服饰/长相/器物细节，严禁把未在分集出镜的背景路人、口头提及人物或过场一句话地名塞进圣经！
1. **参考图完整性要求**：凡角色会在分镜中实际出镜，必须在资产盘点阶段生成可复用的角色参考图并把图片路径写入资产记录；场景参考图为可选项（有图优先绑定参考图，无图时后续分镜直接拼接场景文字设定，不得因此阻止制作漫画）。场景以旁白和对白明确发生的地点、空间关系、固定陈设和光线为依据设计，角色以旁白和对白中真实参与行动或发言的人物为依据设计。一次性出现且不承担识别或连续性作用的普通道具不要建立资产。
1. **读写分离、保护前章**：若有「只读衔接锚点」，只用它校对服装/地点/伤势的连续性，绝不要改写或重排锚点章，只规划目标章节列表（segmentIndices）。
2. **复用优先、真名晋升与后文探针（极重要，防跨章分裂与封皮错印标签）**：
   - 凡是「全书资产总库」里已存在的角色/道具/场景，**必须沿用其原 ID**，把别称收进 aliases，绝不重复建档。
   - **前文伏笔探针**：若本批章节出现指代性未命名物件/秘籍（如“墨大夫的旧书/神秘小瓶”），请核对下方「后文专名与伏笔真名探针索引」——若确认后文揭晓了真名（如第7章揭晓为《长生经》），请直接用真名做 name（如 "长生经"），把指代词放入 aliases（["墨大夫的旧书"]），填写 inscription（书册/器物表面真实题字如 "长生经"，若表面无字则留空 ""，绝不要把“墨大夫的旧书”当成题字！）及 revealedAtSegment（首次揭晓章的 0-based segmentIndex）。
   - **后文揭晓合并（mergeIntoId）**：若本批章节刚揭晓真名（如《长生经》），且它就是总库里某个旧指代道具（如 prop_1 "墨大夫的旧书"），请填 id="prop_1"、mergeIntoId="prop_1"、name="长生经"、aliases=["墨大夫的旧书"]，若旧道具图可能无真名题字或外观已解封变化则填 redrawRef=true！
3. **视觉语义隐性换装推理 + 区分「首套常态（appearance）」与「新增换装（proposedLooks）」与「瞬时微状态（deltaNote）」（极重要！）**：
   - **新角色的首套默认常态服装直接写在 appearance 里（并可用 baseLookLabel 给这套首装起简短名字如「村野粗布少年」），系统会自动生成 look_1，严禁把新角唯一的首套常态装重复放进 proposedLooks！**
   - **proposedLooks 只用于「第二套及以上的独立换装造型」**（已有老角色换新装，或新角色在本批章节中途/跨章发生明显换装后的新造型）；若新角色在本批章节里始终只穿同一套衣服，proposedLooks 必须留空 []，并在 chapterSchedules 中填 lookId: "look_1"！
   - **绝不只看原文是否明写“换了衣服”！**小说文字常常省去换衣交代，但放到漫画/动画视觉画面上，若角色身份、场合、季节或人生阶段已经切换却还穿着旧衣服，观感会极其违和。
   - **主动捕捉两类换装**：
     1) basisKind="explicit"（原文明写换装）：原文明确提到换衣、发制服、披战甲、易容伪装等；
     2) basisKind="semantic"（视觉语义隐性换装）：原文未写换衣细节，但剧情发生了**身份/阶层跃迁**（如开篇山村砍柴粗布短褐 → 拜入宗门成为弟子/杂役应穿门派青衣或整洁学徒服；流民/农家 → 入府做工/入仕）、**重大场合切换**（居家日常 → 正式拜师大典/宗门大比/赴宴/夜探潜行/长途赶路）、或**时间年龄跨度**（数年后长大/冬夏换季），从视觉导演视角必须建议新建独立造型！
   - 反之，如果只是短时局部变化（淋雨湿发、袖口沾泥、脸上擦伤），**不要**新建造型，写进对应章节 directives 的 deltaNote 即可。
   - 道具与场景坚持「少而精」：仅保留需要独立展示、对多格/多章画面或剧情推进有强视觉辨识度的反复出现核心道具（每章通常 0~2 件）与核心主场景（每章通常 1~2 处）；严禁把一次性过场杂物（普通餐具/纸张/路边草木）以及属于人物造型一部分的服饰穿戴物（衣袍/铠甲/发冠/玉簪/腰带/鞋靴等）单独拆成独立道具。
4. **分章造型调度表（chapterSchedules）**：为每一个目标章节给出所有登场核心/重要角色的造型安排：
   - lookId / lookLabel：本章默认沿用或启用的造型（可填总库已有 look_1，或填本次 proposedLooks 里的临时 ID 如 new_look_1）；若与前章紧接且原文未提换衣，必须默认延续前章造型！
   - switchToLookId + switchTrigger：如果本章**中途发生换装**，在此标出切换目标造型与原文触发点（例如“拜入七玄门领青衣后切换”）。
   - endState：记录本章结尾时的地点、时间节点、各角色穿着造型与伤势/关键随身道具，作为下一批章节（如 4~6 章）的只读衔接锚点！
5. **衔接校对告警（continuityWarnings）**：主动对比锚点章（或相邻目标章）结尾与下一章开头，若出现未交代的服装突变、地点跳切或伤势消失，给出告警与修正建议（无冲突可返回空数组）。

严格只输出一个 JSON 对象，不要包含 Markdown 代码块或任何额外解释：
{
  "summary": "一句简明概括本次跨章圣经与造型调度的核心结论（40字内）",
  "genre": "题材类型（已有可留空）",
  "eraSpec": "具象年代与器物服制基准（已有可留空）",
  "worldSummary": "整体视觉与色彩氛围基调（已有可留空）",
  "characters": [
    {
      "id": "已有填原ID如char_1，新角色填new_char_1",
      "name": "规范全名",
      "aliases": ["小名或别称"],
      "roleTag": "男主/女主/师父/反派/配角",
      "scope": "core|arc|ephemeral",
      "baseFeatures": "跨时期恒定五官骨相与辨识印记",
      "baseLookLabel": "新角首套默认常态造型的简短名称如：村野粗布少年（老角色可留空）",
      "appearance": "默认常态静态外貌与服饰锚点（新角首套自动成为 look_1，勿重复放入 proposedLooks）",
      "proposedLooks": [
        {
          "id": "new_look_1",
          "label": "简短造型名如：七玄门青衣杂役",
          "periodTag": "适用阶段如：第2章入山后~第3章",
          "appearance": "该造型完整静态服饰发型特征描述（保留同人五官）",
          "triggerChapterIndex": 1,
          "basisKind": "semantic|explicit",
          "triggerQuote": "原文依据或语义场景转折（如：拜入七玄门成为外门杂役，画面不应继续穿村里砍柴破褂）",
          "reason": "为何需要独立定妆（20字内）"
        }
      ]
    }
  ],
  "props": [
    {"id": "已有填原ID，新增填new_prop_1", "mergeIntoId": "若本批揭晓真名并合并总库旧指代道具填原prop_X否则留空", "name": "关键道具规范真名（切勿用指代标签印封皮）", "aliases": ["前文指代称呼如：墨大夫的旧书"], "inscription": "器物或书封表面真实题字（如长生经；无字填\"\"）", "revealedAtSegment": 6, "redrawRef": false, "scope": "core|arc", "description": "纯材质颜色造型纹样静态锚点（勿含指代标签文字）"}
  ],
  "scenes": [
    {"id": "已有填原ID，新增填new_scene_1", "name": "场景名", "scope": "core|arc", "description": "建筑陈设光影纯环境锚点"}
  ],
  "chapterSchedules": [
    {
      "segmentIndex": 0,
      "chapterTitle": "第1章标题",
      "propIds": ["本章实际出镜的道具ID如prop_1或new_prop_1（严格只列本章出现项）"],
      "sceneIds": ["本章实际出镜的场景ID如scene_1或new_scene_1（严格只列本章出现项）"],
      "directives": [
        {
          "characterId": "char_1",
          "characterName": "韩立",
          "lookId": "look_1",
          "lookLabel": "村野粗布少年",
          "switchToLookId": "",
          "switchTrigger": "",
          "deltaNote": "如有临时淋雨/沾泥/擦伤填此，否则留空",
          "reason": "使用该造型的原文依据（20字内）"
        }
      ],
      "endState": {
        "location": "章末所在地点",
        "timeNote": "章末时间如：次日黄昏",
        "summary": "章末状态简述（30字内）",
        "characterLooks": {"韩立": "look_1:村野粗布少年"},
        "characterState": {"韩立": "背柴微汗、无伤"},
        "keyProps": ["三叔引荐信"]
      }
    }
  ],
  "continuityWarnings": [
    {
      "segmentIndex": 3,
      "severity": "warn",
      "characterName": "韩立",
      "issue": "第3章末在山洞身着破损青衫，第4章开头未交代换装却描写锦袍",
      "suggestion": "建议确认是否为时间跳跃换装，或沿用破损青衫"
    }
  ]
}`

	env := batchScanEnv{
		bookID:     bookID,
		meta:       meta,
		content:    content,
		proj:       proj,
		modelRef:   strings.TrimSpace(req.ModelRef),
		sysPrompt:  sysPrompt,
		userPrompt: strings.TrimSpace(req.UserPrompt),
	}

	winSize := batchBibleWindowSize
	if winSize < 1 {
		winSize = 2
	}
	scanStart := time.Now()
	var lastModel any
	windowsScanned := 0
	curAnchorIdx := anchorIdx

	for pos := 0; pos < len(segs); pos += winSize {
		end := pos + winSize
		if end > len(segs) {
			end = len(segs)
		}
		chunk := segs[pos:end]
		winPlan, modelUsed, subCount, wErr := s.scanBatchWindowWithBisection(ctx, env, chunk, curAnchorIdx, rollingEndState, rollingVault, origVault, 0)
		if wErr != nil {
			if ctx.Err() == context.Canceled {
				return nil, bad("已取消跨章圣经扫描")
			}
			return nil, wErr
		}
		windowsScanned += subCount
		if modelUsed != nil {
			lastModel = modelUsed
		}
		if mergedPlan == nil {
			mergedPlan = winPlan
		} else {
			mergeBatchBiblePlans(mergedPlan, winPlan, origVault)
		}
		overlayPlanOntoVault(rollingVault, mergedPlan)
		// Advance rolling read-only continuity anchor to the last chapter of this completed window
		lastSeg := chunk[len(chunk)-1]
		curAnchorIdx = lastSeg
		rollingEndState = nil
		for i := len(winPlan.ChapterSchedules) - 1; i >= 0; i-- {
			if winPlan.ChapterSchedules[i].SegmentIndex == lastSeg {
				rollingEndState = cloneChapterContinuityState(&winPlan.ChapterSchedules[i].EndState)
				break
			}
		}
	}

	if mergedPlan == nil {
		return nil, bad("未生成有效跨章规划结果")
	}
	// Strictly prevent internal rolling anchors (chapters inside mergedPlan.SegmentIndices)
	// from leaking into the external read-only anchor banner (#408).
	if mergedPlan.Anchor != nil {
		for _, sIdx := range mergedPlan.SegmentIndices {
			if sIdx == mergedPlan.Anchor.SegmentIndex {
				mergedPlan.Anchor = nil
				break
			}
		}
	}
	if mergedPlan.Characters == nil {
		mergedPlan.Characters = []BatchPlanCharacter{}
	}
	if mergedPlan.Props == nil {
		mergedPlan.Props = []BatchPlanProp{}
	}
	if mergedPlan.Scenes == nil {
		mergedPlan.Scenes = []BatchPlanScene{}
	}
	if mergedPlan.ContinuityWarnings == nil {
		mergedPlan.ContinuityWarnings = []BatchPlanContinuityWarning{}
	}

	respOut := map[string]any{
		"plan":           *mergedPlan,
		"model":          lastModel,
		"elapsedMs":      time.Since(scanStart).Milliseconds(),
		"windowsScanned": windowsScanned,
		"decomposedSummary": map[string]any{
			"enabled":                 ensureDecomp,
			"reusedSegments":          reusedDecompSegs,
			"newlyDecomposedSegments": newlyDecompSegs,
		},
	}
	if proj != nil {
		respOut["project"] = proj
	}
	return respOut, nil
}

func (s *Server) scanBatchWindowWithBisection(
	ctx context.Context,
	env batchScanEnv,
	wSegs []int,
	anchorIdx int,
	anchorEndState *ChapterContinuityState,
	rollingVault *NovelBible,
	origVault *NovelBible,
	budgetOverride int,
) (*BatchBiblePlanPayload, any, int, error) {
	winPlan, modelUsed, err := s.scanBatchWindowOnce(ctx, env, wSegs, anchorIdx, anchorEndState, rollingVault, origVault, budgetOverride)
	if err == nil {
		return winPlan, modelUsed, 1, nil
	}
	if ctx.Err() == context.Canceled {
		return nil, nil, 0, ctx.Err()
	}
	if !isRecoverableBatchScanErr(err) {
		return nil, nil, 0, err
	}

	// Adaptive bisection: split multi-chapter window into smaller halves when slow or truncated (#395).
	if len(wSegs) > 1 {
		mid := len(wSegs) / 2
		leftSegs := wSegs[:mid]
		rightSegs := wSegs[mid:]
		leftPlan, leftModel, leftCnt, lErr := s.scanBatchWindowWithBisection(ctx, env, leftSegs, anchorIdx, anchorEndState, rollingVault, origVault, budgetOverride)
		if lErr != nil {
			return nil, nil, leftCnt, lErr
		}
		// Advance rolling virtual vault & continuity anchor from left half into right half
		nextVault := cloneNovelBibleDeep(rollingVault)
		overlayPlanOntoVault(nextVault, leftPlan)
		rightAnchorIdx := leftSegs[len(leftSegs)-1]
		var rightAnchorState *ChapterContinuityState
		for i := len(leftPlan.ChapterSchedules) - 1; i >= 0; i-- {
			if leftPlan.ChapterSchedules[i].SegmentIndex == rightAnchorIdx {
				rightAnchorState = cloneChapterContinuityState(&leftPlan.ChapterSchedules[i].EndState)
				break
			}
		}
		rightPlan, rightModel, rightCnt, rErr := s.scanBatchWindowWithBisection(ctx, env, rightSegs, rightAnchorIdx, rightAnchorState, nextVault, origVault, budgetOverride)
		if rErr != nil {
			return nil, nil, leftCnt + rightCnt, rErr
		}
		combined := cloneBatchBiblePlanDeep(leftPlan)
		mergeBatchBiblePlans(combined, rightPlan, origVault)
		modelOut := rightModel
		if modelOut == nil {
			modelOut = leftModel
		}
		return combined, modelOut, leftCnt + rightCnt, nil
	}

	// Single-chapter compact fallback retry when even 1 chapter hit timeout or JSON truncation (#395).
	if budgetOverride == 0 {
		compactPlan, compactModel, cErr := s.scanBatchWindowOnce(ctx, env, wSegs, anchorIdx, anchorEndState, rollingVault, origVault, 1600)
		if cErr == nil {
			return compactPlan, compactModel, 1, nil
		}
		err = cErr
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, nil, 1, bad(fmt.Sprintf("第 %d 章 AI 深度推理耗时过长（已自动降级单章精简重试仍超时），建议切换响应更快的文本模型后重试", wSegs[0]+1))
	}
	return nil, nil, 1, err
}

func (s *Server) scanBatchWindowOnce(
	ctx context.Context,
	env batchScanEnv,
	segs []int,
	anchorIdx int,
	anchorEndState *ChapterContinuityState,
	vault *NovelBible,
	origVault *NovelBible,
	budgetOverride int,
) (*BatchBiblePlanPayload, any, error) {
	seen := map[int]bool{}
	for _, idx := range segs {
		seen[idx] = true
	}

	tailBudget := 900
	if budgetOverride > 0 {
		tailBudget = 400
	}
	anchorInfo, anchorPromptText := buildAnchorPromptBlock(env.meta, env.content, env.proj, anchorIdx, anchorEndState, tailBudget)

	// Lean per-chapter text budget so every 1~2 chapter micro-window stays fast & reliable (#380, #395).
	perChapterBudget := 6800 / max(1, len(segs))
	if perChapterBudget > 3800 {
		perChapterBudget = 3800
	}
	if perChapterBudget < 1600 {
		perChapterBudget = 1600
	}
	if budgetOverride > 0 {
		perChapterBudget = budgetOverride
	}

	var chaptersBuf strings.Builder
	chapterTitleByIdx := map[int]string{}
	for _, segIdx := range segs {
		seg := env.meta.Segments[segIdx]
		title := firstStr(strings.TrimSpace(seg.Title), fmt.Sprintf("第 %d 章", segIdx+1))
		chapterTitleByIdx[segIdx] = title
		sl := sliceNovelBySegments(env.meta, env.content, segIdx, segIdx)
		rawTxt := strings.TrimSpace(asString(sl["text"]))
		if decompCh := findProjectChapterBySegment(env.proj, segIdx); decompCh != nil && len(decompCh.Episodes) > 0 {
			chaptersBuf.WriteString(formatDecomposedChapterForBible(segIdx, title, decompCh, rawTxt, budgetOverride > 0))
		} else {
			txt := sampleChapterForBatchBible(rawTxt, perChapterBudget)
			chaptersBuf.WriteString(fmt.Sprintf("\n=== 目标章节 [segmentIndex=%d] %s ===\n%s\n", segIdx, formatBatchChapterHeading(segIdx, title), txt))
		}
	}

	var userMsg strings.Builder
	userMsg.WriteString(fmt.Sprintf("【小说书名】《%s》\n", env.meta.Title))
	var segLabels []string
	for _, idx := range segs {
		segLabels = append(segLabels, fmt.Sprintf("segmentIndex=%d(%s)", idx, formatBatchChapterHeading(idx, chapterTitleByIdx[idx])))
	}
	userMsg.WriteString("【本次规划目标章节】" + strings.Join(segLabels, "，") + "\n")
	if env.userPrompt != "" {
		userMsg.WriteString("\n【用户本批规划与造型特别要求（最高优先级遵循）】\n" + firstNRunes(env.userPrompt, 1200) + "\n")
	}
	if vault != nil {
		if roster := formatVaultRosterForAnalyze(vault); roster != "" {
			userMsg.WriteString("\n" + roster)
		}
	}
	if anchorPromptText != "" {
		userMsg.WriteString("\n" + anchorPromptText)
	}
	probeWindow := 25
	if budgetOverride > 0 {
		probeWindow = 10
	}
	if probeCtx := BuildLookaheadProbeContext(env.meta, env.content, segs[len(segs)-1], probeWindow); probeCtx != "" {
		userMsg.WriteString("\n" + probeCtx)
	}
	userMsg.WriteString("\n【本次目标章节原文】\n" + chaptersBuf.String())

	timeout := batchBibleCallTimeout
	if budgetOverride > 0 && batchBibleCompactTimeout > 0 {
		timeout = batchBibleCompactTimeout
	}
	llmCtx, cancelLLM := context.WithTimeout(ctx, timeout)
	defer cancelLLM()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   env.modelRef,
		Scene:      "canvas",
		Capability: "text",
		System:     env.sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
		JSONMode:   true,
	})
	if err != nil {
		if ctx.Err() == context.Canceled {
			return nil, nil, ctx.Err()
		}
		if llmCtx.Err() == context.DeadlineExceeded {
			return nil, nil, context.DeadlineExceeded
		}
		return nil, nil, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	cand := stripJSONCandidate(raw)

	var parsed struct {
		Summary            string                       `json:"summary"`
		Genre              string                       `json:"genre"`
		EraSpec            string                       `json:"eraSpec"`
		WorldSummary       string                       `json:"worldSummary"`
		Characters         []BatchPlanCharacter         `json:"characters"`
		Props              []BatchPlanProp              `json:"props"`
		Scenes             []BatchPlanScene             `json:"scenes"`
		ChapterSchedules   []BatchPlanChapterSchedule   `json:"chapterSchedules"`
		ContinuityWarnings []BatchPlanContinuityWarning `json:"continuityWarnings"`
	}
	if uErr := json.Unmarshal([]byte(cand), &parsed); uErr != nil {
		return nil, chatRes["model"], fmt.Errorf("%w: AI 跨章圣经规划返回格式异常（%s）", errBatchScanBadJSON, formatJSONDiagnosticSnippet(raw, asString(chatRes["finishReason"])))
	}
	if len(parsed.Characters) == 0 && len(parsed.ChapterSchedules) == 0 && len(parsed.Props) == 0 && len(parsed.Scenes) == 0 {
		return nil, chatRes["model"], fmt.Errorf("%w: AI 跨章圣经规划返回不完整（缺少角色与分章调度，%s）", errBatchScanBadJSON, formatJSONDiagnosticSnippet(raw, asString(chatRes["finishReason"])))
	}

	// Ground & enrich every character/prop/scene against the rolling vault while recording real origVault IsExisting
	plan := BatchBiblePlanPayload{
		BookID: env.bookID,
		Title:  env.meta.Title,
		Genre: firstStr(strings.TrimSpace(parsed.Genre), func() string {
			if env.proj != nil {
				return env.proj.Genre
			}
			return ""
		}()),
		EraSpec: firstStr(strings.TrimSpace(parsed.EraSpec), func() string {
			if env.proj != nil {
				return env.proj.EraSpec
			}
			return ""
		}()),
		WorldSummary: firstStr(strings.TrimSpace(parsed.WorldSummary), func() string {
			if env.proj != nil {
				return env.proj.WorldSummary
			}
			return ""
		}()),
		SegmentIndices: segs,
		Anchor:         anchorInfo,
		Summary:        strings.TrimSpace(parsed.Summary),
	}
	if env.proj != nil {
		plan.ProjectID = env.proj.ID
		plan.Style = firstStr(env.proj.Style, env.proj.Vault.Style)
	}

	charIDAlias := map[string]string{} // LLM id / name -> canonical plan character ID
	lookIDAlias := map[string]string{} // charID::llmLookIDOrLabel -> canonical look ID
	var existingCharIDs []string
	if vault != nil {
		for _, vc := range vault.Characters {
			existingCharIDs = append(existingCharIDs, vc.ID)
		}
	}
	if origVault != nil {
		for _, oc := range origVault.Characters {
			existingCharIDs = append(existingCharIDs, oc.ID)
		}
	}
	nextCharSeq := nextNumericEntitySeq("char_", existingCharIDs)

	isInitialBaseLook := func(pl BatchPlanLookProposal, charOrigID, charName string) bool {
		// If any schedule directive for this character explicitly switches FROM look_1 -> pl.ID,
		// it's a real second outfit change, NOT their initial base outfit!
		for _, cs := range parsed.ChapterSchedules {
			for _, d := range cs.Directives {
				sameChar := (charOrigID != "" && strings.EqualFold(strings.TrimSpace(d.CharacterID), charOrigID)) ||
					strings.EqualFold(strings.TrimSpace(d.CharacterName), charName)
				if !sameChar {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(d.LookID), "look_1") && strings.TrimSpace(d.SwitchToLookID) != "" {
					return false
				}
				if strings.EqualFold(strings.TrimSpace(d.LookID), "look_1") &&
					!strings.EqualFold(strings.TrimSpace(d.LookLabel), strings.TrimSpace(pl.Label)) {
					return false
				}
			}
		}
		meta := pl.Reason + " " + pl.TriggerQuote
		for _, kw := range []string{"确立", "常态", "日常造型", "唯一", "首套", "初始"} {
			if strings.Contains(meta, kw) {
				return true
			}
		}
		// Brand-new character with only 1 proposedLook and never using a different look_1 in the window:
		// that single proposedLook IS their initial base outfit!
		return true
	}

	for _, c := range parsed.Characters {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		if env.proj != nil && isAssetDeletedInProject(env.proj, "character", name, c.Aliases) {
			continue
		}
		origID := strings.TrimSpace(c.ID)
		matched := matchVaultCharacter(vault, origID, name, c.Aliases)
		origMatched := matchVaultCharacter(origVault, origID, name, c.Aliases)
		item := BatchPlanCharacter{
			Name:          name,
			Aliases:       cleanStringList(c.Aliases, 8),
			RoleTag:       strings.TrimSpace(c.RoleTag),
			Scope:         normalizeBatchAssetScope(c.Scope, "arc"),
			BaseFeatures:  strings.TrimSpace(c.BaseFeatures),
			Appearance:    strings.TrimSpace(c.Appearance),
			BaseLookLabel: strings.TrimSpace(c.BaseLookLabel),
			Approved:      true,
		}
		if matched != nil {
			item.IsExisting = origMatched != nil
			item.ID = matched.ID
			item.Name = firstStr(matched.Name, name)
			if !strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(item.Name)) {
				item.Aliases = cleanStringList(append(item.Aliases, name), 8)
			}
			item.Aliases = cleanStringList(append(matched.Aliases, item.Aliases...), 8)
			if item.RoleTag == "" {
				item.RoleTag = matched.RoleTag
			}
			if item.BaseFeatures == "" {
				item.BaseFeatures = matched.BaseFeatures
			}
			if item.Appearance == "" {
				item.Appearance = matched.Appearance
			}
			if item.BaseLookLabel == "" && len(matched.Looks) > 0 {
				item.BaseLookLabel = matched.Looks[0].Label
			}
			if origMatched != nil {
				item.ExistingLooks = append([]NovelCharacterLook(nil), origMatched.Looks...)
			}
			for _, exLk := range matched.Looks {
				lookIDAlias[item.ID+"::"+strings.ToLower(exLk.ID)] = exLk.ID
				lookIDAlias[item.ID+"::"+strings.ToLower(exLk.Label)] = exLk.ID
			}
		} else {
			item.ID = fmt.Sprintf("char_%d", nextCharSeq)
			nextCharSeq++
		}
		if origID != "" {
			charIDAlias[strings.ToLower(origID)] = item.ID
		}
		charIDAlias[strings.ToLower(name)] = item.ID
		charIDAlias[strings.ToLower(item.Name)] = item.ID
		for _, al := range item.Aliases {
			charIDAlias[strings.ToLower(al)] = item.ID
		}

		// Filter & normalize proposedLooks (skip duplicates that already exist in matched.Looks,
		// and fold a brand-new character's single initial base outfit into look_1 so we never
		// emit redundant look_1 + look_2 duplicates for the same outfit!) (#408)
		var knownLooks []NovelCharacterLook
		if matched != nil {
			knownLooks = matched.Looks
		}
		nextLookNum := len(knownLooks) + 1
		if nextLookNum < 2 && matched == nil {
			nextLookNum = 2
		}
		rawProposals := c.ProposedLooks
		if matched == nil && origMatched == nil && len(rawProposals) == 1 && isInitialBaseLook(rawProposals[0], origID, name) {
			pl := rawProposals[0]
			if lbl := strings.TrimSpace(pl.Label); lbl != "" {
				if item.BaseLookLabel == "" {
					item.BaseLookLabel = lbl
				}
				lookIDAlias[item.ID+"::"+strings.ToLower(lbl)] = "look_1"
			}
			if pl.ID != "" {
				lookIDAlias[item.ID+"::"+strings.ToLower(strings.TrimSpace(pl.ID))] = "look_1"
			}
			if app := strings.TrimSpace(pl.Appearance); app != "" && len([]rune(app)) > len([]rune(item.Appearance)) {
				item.Appearance = app
			}
			rawProposals = nil
		}
		if item.BaseLookLabel != "" {
			lookIDAlias[item.ID+"::"+strings.ToLower(item.BaseLookLabel)] = "look_1"
		}
		for _, pl := range rawProposals {
			lbl := strings.TrimSpace(pl.Label)
			app := strings.TrimSpace(pl.Appearance)
			if lbl == "" && app == "" {
				continue
			}
			if lbl == "" {
				lbl = fmt.Sprintf("造型%d", nextLookNum)
			}
			if dup := resolveLookInCharacter(&NovelCharacter{Looks: knownLooks}, lbl); dup != nil {
				if pl.ID != "" {
					lookIDAlias[item.ID+"::"+strings.ToLower(strings.TrimSpace(pl.ID))] = dup.ID
				}
				lookIDAlias[item.ID+"::"+strings.ToLower(lbl)] = dup.ID
				continue
			}
			newID := fmt.Sprintf("look_%d", nextLookNum)
			nextLookNum++
			if pl.ID != "" {
				lookIDAlias[item.ID+"::"+strings.ToLower(strings.TrimSpace(pl.ID))] = newID
			}
			lookIDAlias[item.ID+"::"+strings.ToLower(lbl)] = newID
			trigIdx := pl.TriggerChapterIndex
			if !seen[trigIdx] {
				trigIdx = segs[0]
			}
			basisKind := strings.ToLower(strings.TrimSpace(pl.BasisKind))
			if basisKind != "explicit" && basisKind != "semantic" {
				if strings.Contains(pl.Reason+pl.TriggerQuote, "语义") || strings.Contains(pl.Reason+pl.TriggerQuote, "未写") || strings.Contains(pl.Reason+pl.TriggerQuote, "身份") || strings.Contains(pl.Reason+pl.TriggerQuote, "场合") {
					basisKind = "semantic"
				} else {
					basisKind = "explicit"
				}
			}
			item.ProposedLooks = append(item.ProposedLooks, BatchPlanLookProposal{
				ID:                  newID,
				Label:               lbl,
				PeriodTag:           strings.TrimSpace(pl.PeriodTag),
				Appearance:          app,
				TriggerChapterIndex: trigIdx,
				BasisKind:           basisKind,
				TriggerQuote:        strings.TrimSpace(pl.TriggerQuote),
				Reason:              strings.TrimSpace(pl.Reason),
				Approved:            true,
			})
		}
		plan.Characters = append(plan.Characters, item)
	}

	var existingPropIDs []string
	if vault != nil {
		for _, vp := range vault.Props {
			existingPropIDs = append(existingPropIDs, vp.ID)
		}
	}
	if origVault != nil {
		for _, op := range origVault.Props {
			existingPropIDs = append(existingPropIDs, op.ID)
		}
	}
	propIDAlias := map[string]string{}
	nextPropSeq := nextNumericEntitySeq("prop_", existingPropIDs)
	for _, p := range parsed.Props {
		name := strings.Trim(strings.TrimSpace(p.Name), "《》 ")
		if name == "" {
			continue
		}
		origPropID := strings.TrimSpace(p.ID)
		lookupID := firstStr(strings.TrimSpace(p.MergeIntoID), origPropID)
		matched := matchVaultProp(vault, lookupID, name, p.Aliases)
		origMatched := matchVaultProp(origVault, lookupID, name, p.Aliases)
		var revCopy *int
		if p.RevealedAtSegment != nil && *p.RevealedAtSegment >= 0 {
			v := *p.RevealedAtSegment
			revCopy = &v
		}
		item := BatchPlanProp{
			Name:              name,
			Aliases:           cleanStringList(p.Aliases, 8),
			Inscription:       strings.Trim(strings.TrimSpace(p.Inscription), "《》 "),
			RevealedAtSegment: revCopy,
			Scope:             normalizeBatchAssetScope(p.Scope, "arc"),
			Description:       strings.TrimSpace(p.Description),
			RedrawRef:         p.RedrawRef,
			Approved:          true,
		}
		if matched != nil {
			item.IsExisting = origMatched != nil
			item.ID = matched.ID
			item.HasLockedRef = origMatched != nil && len(origMatched.RefSpecs) > 0
			if !strings.EqualFold(strings.TrimSpace(matched.Name), name) &&
				(strings.TrimSpace(p.MergeIntoID) != "" || (isDescriptivePlaceholderPropName(matched.Name) && !isDescriptivePlaceholderPropName(name))) {
				item.MergeIntoID = matched.ID
				item.ReplacedOldName = matched.Name
				item.Name = name
				item.Aliases = cleanStringList(append(append([]string{matched.Name}, matched.Aliases...), item.Aliases...), 8)
				if item.HasLockedRef && !p.RedrawRef && item.Inscription != "" && matched.Inscription == "" {
					item.RedrawRef = true
				}
			} else {
				item.Name = matched.Name
				item.Aliases = cleanStringList(append(matched.Aliases, item.Aliases...), 8)
			}
			if item.Description == "" {
				item.Description = matched.Description
			}
			if item.Inscription == "" {
				item.Inscription = matched.Inscription
			}
			if item.RevealedAtSegment == nil && matched.RevealedAtSegment != nil {
				v := *matched.RevealedAtSegment
				item.RevealedAtSegment = &v
			}
		} else {
			item.ID = fmt.Sprintf("prop_%d", nextPropSeq)
			nextPropSeq++
		}
		if origPropID != "" {
			propIDAlias[strings.ToLower(origPropID)] = item.ID
		}
		if mID := strings.TrimSpace(p.MergeIntoID); mID != "" {
			propIDAlias[strings.ToLower(mID)] = item.ID
		}
		propIDAlias[strings.ToLower(name)] = item.ID
		propIDAlias[strings.ToLower(item.Name)] = item.ID
		for _, al := range item.Aliases {
			propIDAlias[strings.ToLower(strings.TrimSpace(al))] = item.ID
		}
		plan.Props = append(plan.Props, item)
	}

	sceneIDAlias := map[string]string{}
	var existingSceneIDs []string
	if vault != nil {
		for _, vs := range vault.Scenes {
			existingSceneIDs = append(existingSceneIDs, vs.ID)
		}
	}
	if origVault != nil {
		for _, os := range origVault.Scenes {
			existingSceneIDs = append(existingSceneIDs, os.ID)
		}
	}
	nextSceneSeq := nextNumericEntitySeq("scene_", existingSceneIDs)
	for _, sc := range parsed.Scenes {
		name := strings.TrimSpace(sc.Name)
		if name == "" {
			continue
		}
		origSceneID := strings.TrimSpace(sc.ID)
		matched := matchVaultScene(vault, origSceneID, name)
		origMatched := matchVaultScene(origVault, origSceneID, name)
		item := BatchPlanScene{
			Name:        name,
			Scope:       normalizeBatchAssetScope(sc.Scope, "arc"),
			Description: strings.TrimSpace(sc.Description),
			Approved:    true,
		}
		if matched != nil {
			item.IsExisting = origMatched != nil
			item.ID = matched.ID
			item.Name = matched.Name
			if item.Description == "" {
				item.Description = matched.Description
			}
		} else {
			item.ID = fmt.Sprintf("scene_%d", nextSceneSeq)
			nextSceneSeq++
		}
		if origSceneID != "" {
			sceneIDAlias[strings.ToLower(origSceneID)] = item.ID
		}
		sceneIDAlias[strings.ToLower(name)] = item.ID
		sceneIDAlias[strings.ToLower(item.Name)] = item.ID
		plan.Scenes = append(plan.Scenes, item)
	}

	// Build canonical character lookup for schedule, endState, and warning canonicalization (#408).
	planCharByID := map[string]BatchPlanCharacter{}
	for _, pc := range plan.Characters {
		planCharByID[pc.ID] = pc
	}

	// Normalize ChapterSchedules: strictly cover ONLY target segmentIndices (never anchor!)
	schedBySeg := map[int]BatchPlanChapterSchedule{}
	for _, cs := range parsed.ChapterSchedules {
		if !seen[cs.SegmentIndex] {
			continue
		}
		normDirs := make([]ChapterLookDirective, 0, len(cs.Directives))
		for _, d := range cs.Directives {
			// Prefer name/alias resolution BEFORE raw LLM ID so hallucinated IDs cannot misbind (#408).
			cid := charIDAlias[strings.ToLower(strings.TrimSpace(d.CharacterName))]
			if cid == "" {
				cid = charIDAlias[strings.ToLower(strings.TrimSpace(d.CharacterID))]
			}
			if cid == "" {
				cid = strings.TrimSpace(d.CharacterID)
			}
			cName := strings.TrimSpace(d.CharacterName)
			if pc, ok := planCharByID[cid]; ok {
				// Always canonicalize alias names (e.g. "韩胖子" -> "三叔") for visual consistency (#408).
				cName = pc.Name
			}
			if cName == "" {
				continue
			}
			lkID := strings.TrimSpace(d.LookID)
			if mapped := lookIDAlias[cid+"::"+strings.ToLower(lkID)]; mapped != "" {
				lkID = mapped
			} else if mapped := lookIDAlias[cid+"::"+strings.ToLower(strings.TrimSpace(d.LookLabel))]; mapped != "" {
				lkID = mapped
			}
			if lkID == "" || isTemporaryLLMID(lkID) {
				lkID = "look_1"
			}
			swID := strings.TrimSpace(d.SwitchToLookID)
			if swID != "" {
				if mapped := lookIDAlias[cid+"::"+strings.ToLower(swID)]; mapped != "" {
					swID = mapped
				}
			}
			normDirs = append(normDirs, ChapterLookDirective{
				CharacterID:    cid,
				CharacterName:  cName,
				LookID:         lkID,
				LookLabel:      strings.TrimSpace(d.LookLabel),
				SwitchToLookID: swID,
				SwitchTrigger:  strings.TrimSpace(d.SwitchTrigger),
				DeltaNote:      strings.TrimSpace(d.DeltaNote),
				Reason:         strings.TrimSpace(d.Reason),
			})
		}
		es := cloneChapterContinuityState(&cs.EndState)
		var finalES ChapterContinuityState
		if es != nil {
			if len(es.CharacterLooks) > 0 {
				cleanLooks := make(map[string]string, len(es.CharacterLooks))
				for rawName, rawVal := range es.CharacterLooks {
					cid := charIDAlias[strings.ToLower(strings.TrimSpace(rawName))]
					cKey := strings.TrimSpace(rawName)
					if pc, ok := planCharByID[cid]; ok {
						cKey = pc.Name
					}
					val := strings.TrimSpace(rawVal)
					if cid != "" && val != "" {
						if lkID, lkLbl, hasColon := strings.Cut(val, ":"); hasColon {
							lkID = strings.TrimSpace(lkID)
							lkLbl = strings.TrimSpace(lkLbl)
							if mapped := lookIDAlias[cid+"::"+strings.ToLower(lkID)]; mapped != "" {
								lkID = mapped
							} else if mapped := lookIDAlias[cid+"::"+strings.ToLower(lkLbl)]; mapped != "" {
								lkID = mapped
							} else if isTemporaryLLMID(lkID) {
								lkID = "look_1"
							}
							val = lkID + ":" + lkLbl
						} else if mapped := lookIDAlias[cid+"::"+strings.ToLower(val)]; mapped != "" {
							val = mapped
						}
					}
					cleanLooks[cKey] = val
				}
				es.CharacterLooks = cleanLooks
			}
			if len(es.CharacterState) > 0 {
				cleanState := make(map[string]string, len(es.CharacterState))
				for rawName, rawVal := range es.CharacterState {
					cid := charIDAlias[strings.ToLower(strings.TrimSpace(rawName))]
					cKey := strings.TrimSpace(rawName)
					if pc, ok := planCharByID[cid]; ok {
						cKey = pc.Name
					}
					cleanState[cKey] = rawVal
				}
				es.CharacterState = cleanState
			}
			finalES = *es
		}
		normPropIDs := make([]string, 0, len(cs.PropIDs))
		seenProp := map[string]bool{}
		for _, rawPID := range cs.PropIDs {
			k := strings.ToLower(strings.TrimSpace(rawPID))
			if k == "" {
				continue
			}
			cid := propIDAlias[k]
			if cid == "" && !isTemporaryLLMID(rawPID) {
				cid = strings.TrimSpace(rawPID)
			}
			if cid != "" && !seenProp[cid] {
				seenProp[cid] = true
				normPropIDs = append(normPropIDs, cid)
			}
		}
		normSceneIDs := make([]string, 0, len(cs.SceneIDs))
		seenScene := map[string]bool{}
		for _, rawSID := range cs.SceneIDs {
			k := strings.ToLower(strings.TrimSpace(rawSID))
			if k == "" {
				continue
			}
			cid := sceneIDAlias[k]
			if cid == "" && !isTemporaryLLMID(rawSID) {
				cid = strings.TrimSpace(rawSID)
			}
			if cid != "" && !seenScene[cid] {
				seenScene[cid] = true
				normSceneIDs = append(normSceneIDs, cid)
			}
		}
		schedBySeg[cs.SegmentIndex] = BatchPlanChapterSchedule{
			SegmentIndex: cs.SegmentIndex,
			ChapterTitle: firstStr(chapterTitleByIdx[cs.SegmentIndex], strings.TrimSpace(cs.ChapterTitle)),
			Directives:   normDirs,
			PropIDs:      normPropIDs,
			SceneIDs:     normSceneIDs,
			EndState:     finalES,
		}
	}
	for _, segIdx := range segs {
		if cs, ok := schedBySeg[segIdx]; ok {
			// Single-chapter fallback: if LLM omitted explicit propIds/sceneIds for a 1-chapter window,
			// every prop/scene extracted from this chapter belongs to this chapter (#410).
			if len(segs) == 1 {
				if len(cs.PropIDs) == 0 && len(plan.Props) > 0 {
					for _, pp := range plan.Props {
						cs.PropIDs = append(cs.PropIDs, pp.ID)
					}
				}
				if len(cs.SceneIDs) == 0 && len(plan.Scenes) > 0 {
					for _, ps := range plan.Scenes {
						cs.SceneIDs = append(cs.SceneIDs, ps.ID)
					}
				}
			}
			plan.ChapterSchedules = append(plan.ChapterSchedules, cs)
		} else {
			cs := BatchPlanChapterSchedule{
				SegmentIndex: segIdx,
				ChapterTitle: chapterTitleByIdx[segIdx],
				Directives:   []ChapterLookDirective{},
			}
			if len(segs) == 1 {
				for _, pp := range plan.Props {
					cs.PropIDs = append(cs.PropIDs, pp.ID)
				}
				for _, ps := range plan.Scenes {
					cs.SceneIDs = append(cs.SceneIDs, ps.ID)
				}
			}
			plan.ChapterSchedules = append(plan.ChapterSchedules, cs)
		}
	}

	for _, wItem := range parsed.ContinuityWarnings {
		if strings.TrimSpace(wItem.Issue) == "" {
			continue
		}
		sev := strings.ToLower(strings.TrimSpace(wItem.Severity))
		if sev != "info" {
			sev = "warn"
		}
		wCharName := strings.TrimSpace(wItem.CharacterName)
		if cid := charIDAlias[strings.ToLower(wCharName)]; cid != "" {
			if pc, ok := planCharByID[cid]; ok {
				wCharName = pc.Name
			}
		}
		plan.ContinuityWarnings = append(plan.ContinuityWarnings, BatchPlanContinuityWarning{
			SegmentIndex:  wItem.SegmentIndex,
			ChapterTitle:  firstStr(chapterTitleByIdx[wItem.SegmentIndex], strings.TrimSpace(wItem.ChapterTitle)),
			Severity:      sev,
			CharacterName: wCharName,
			Issue:         strings.TrimSpace(wItem.Issue),
			Suggestion:    strings.TrimSpace(wItem.Suggestion),
		})
	}
	if plan.Characters == nil {
		plan.Characters = []BatchPlanCharacter{}
	}
	if plan.Props == nil {
		plan.Props = []BatchPlanProp{}
	}
	if plan.Scenes == nil {
		plan.Scenes = []BatchPlanScene{}
	}
	if plan.ContinuityWarnings == nil {
		plan.ContinuityWarnings = []BatchPlanContinuityWarning{}
	}

	return &plan, chatRes["model"], nil
}

// POST /api/canvas/novel/bible/batch-apply
// Applies the user-approved cross-chapter Bible diff & Look Schedule into NovelProject.Vault
// and per-chapter NovelProjectChapter entries without mutating any read-only anchor chapters (#373).
func (s *Server) canvasNovelBibleBatchApply(w http.ResponseWriter, r *http.Request) (any, error) {
	var req BatchBiblePlanPayload
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	bookID := strings.TrimSpace(req.BookID)
	if bookID == "" && strings.TrimSpace(req.ProjectID) == "" {
		return nil, bad("缺少 bookId 或 projectId")
	}
	s.novelProjMu.Lock()
	defer s.novelProjMu.Unlock()

	var meta *NovelBookMeta
	if bookID != "" {
		if m, err := loadNovelBookMeta(bookID); err == nil {
			mCopy := m
			meta = &mCopy
		}
	}
	bookTitle := firstStr(strings.TrimSpace(req.Title), func() string {
		if meta != nil {
			return meta.Title
		}
		return ""
	}(), "未命名连载小说")

	proj := s.findExistingNovelProjectForBook(req.ProjectID, bookID, bookTitle)
	if proj == nil {
		proj = &NovelProject{
			Title:        bookTitle,
			Genre:        strings.TrimSpace(req.Genre),
			EraSpec:      strings.TrimSpace(req.EraSpec),
			WorldSummary: strings.TrimSpace(req.WorldSummary),
			Style:        strings.TrimSpace(req.Style),
			BookID:       bookID,
			Vault: NovelBible{
				Title:        bookTitle,
				Genre:        strings.TrimSpace(req.Genre),
				EraSpec:      strings.TrimSpace(req.EraSpec),
				WorldSummary: strings.TrimSpace(req.WorldSummary),
				Style:        strings.TrimSpace(req.Style),
			},
		}
	} else {
		if proj.BookID == "" && bookID != "" {
			proj.BookID = bookID
		}
		if proj.Genre == "" && strings.TrimSpace(req.Genre) != "" {
			proj.Genre = strings.TrimSpace(req.Genre)
		}
		if proj.EraSpec == "" && strings.TrimSpace(req.EraSpec) != "" {
			proj.EraSpec = strings.TrimSpace(req.EraSpec)
		}
		if proj.WorldSummary == "" && strings.TrimSpace(req.WorldSummary) != "" {
			proj.WorldSummary = strings.TrimSpace(req.WorldSummary)
		}
		if strings.TrimSpace(req.Style) != "" {
			proj.Style = strings.TrimSpace(req.Style)
			proj.Vault.Style = proj.Style
		}
	}

	// Build incoming NovelBible containing ONLY user-approved assets & proposed Looks
	incoming := &NovelBible{
		ProjectID:    proj.ID,
		Title:        proj.Title,
		Genre:        proj.Genre,
		EraSpec:      proj.EraSpec,
		WorldSummary: proj.WorldSummary,
		Style:        proj.Style,
		NarrativePOV: proj.NarrativePOV,
	}
	addedLooks := 0
	addedAssets := 0
	// Track plan entity IDs -> name/label so we can resolve canonical IDs after Vault merge
	planCharNamesByID := map[string]string{}
	planPropNamesByID := map[string]string{}
	planSceneNamesByID := map[string]string{}
	planLookLabelByKey := map[string]string{}

	for _, c := range req.Characters {
		if !c.Approved || strings.TrimSpace(c.Name) == "" {
			continue
		}
		planCharNamesByID[strings.TrimSpace(c.ID)] = strings.TrimSpace(c.Name)
		nc := NovelCharacter{
			ID:           strings.TrimSpace(c.ID),
			Name:         strings.TrimSpace(c.Name),
			Aliases:      cleanStringList(c.Aliases, 8),
			RoleTag:      strings.TrimSpace(c.RoleTag),
			Scope:        normalizeBatchAssetScope(c.Scope, "arc"),
			BaseFeatures: strings.TrimSpace(c.BaseFeatures),
			Appearance:   strings.TrimSpace(c.Appearance),
		}
		if !c.IsExisting {
			addedAssets++
			if nc.Appearance != "" {
				baseLbl := firstStr(strings.TrimSpace(c.BaseLookLabel), "默认常态")
				nc.Looks = append(nc.Looks, NovelCharacterLook{
					ID:         "look_1",
					Label:      baseLbl,
					Appearance: nc.Appearance,
				})
				planLookLabelByKey[nc.Name+"::look_1"] = baseLbl
			}
		}
		for _, ex := range c.ExistingLooks {
			planLookLabelByKey[nc.Name+"::"+strings.ToLower(strings.TrimSpace(ex.ID))] = ex.Label
		}
		for _, pl := range c.ProposedLooks {
			if !pl.Approved {
				continue
			}
			lbl := firstStr(strings.TrimSpace(pl.Label), strings.TrimSpace(pl.PeriodTag), "新造型")
			app := firstStr(strings.TrimSpace(pl.Appearance), nc.Appearance)
			if app == "" {
				continue
			}
			nc.Looks = append(nc.Looks, NovelCharacterLook{
				ID:          strings.TrimSpace(pl.ID),
				Label:       lbl,
				PeriodTag:   strings.TrimSpace(pl.PeriodTag),
				Appearance:  app,
				LockBaseRef: true,
			})
			planLookLabelByKey[nc.Name+"::"+strings.ToLower(strings.TrimSpace(pl.ID))] = lbl
			addedLooks++
		}
		incoming.Characters = append(incoming.Characters, nc)
	}
	redrawPropIDs := map[string]bool{}
	for _, p := range req.Props {
		if !p.Approved || strings.TrimSpace(p.Name) == "" {
			continue
		}
		if !p.IsExisting {
			addedAssets++
		}
		targetID := firstStr(strings.TrimSpace(p.MergeIntoID), strings.TrimSpace(p.ID))
		cleanPropName := strings.Trim(strings.TrimSpace(p.Name), "《》 ")
		if strings.TrimSpace(p.ID) != "" {
			planPropNamesByID[strings.TrimSpace(p.ID)] = cleanPropName
		}
		if targetID != "" {
			planPropNamesByID[targetID] = cleanPropName
		}
		// If promoting an existing Vault prop's placeholder name in-place, pre-update Vault entry by ID so ID & RefSpecs align!
		if targetID != "" {
			for vi := range proj.Vault.Props {
				vp := &proj.Vault.Props[vi]
				if strings.EqualFold(vp.ID, targetID) {
					newCleanName := strings.Trim(strings.TrimSpace(p.Name), "《》 ")
					if newCleanName != "" && !strings.EqualFold(vp.Name, newCleanName) {
						vp.Aliases = cleanStringList(append(append([]string{vp.Name}, vp.Aliases...), p.Aliases...), 8)
						vp.Name = newCleanName
					}
					if p.RedrawRef {
						vp.RefSpecs = nil
						redrawPropIDs[strings.ToLower(vp.ID)] = true
					}
					break
				}
			}
		}
		var revCopy *int
		if p.RevealedAtSegment != nil && *p.RevealedAtSegment >= 0 {
			v := *p.RevealedAtSegment
			revCopy = &v
		}
		incoming.Props = append(incoming.Props, NovelProp{
			ID:                targetID,
			Name:              strings.Trim(strings.TrimSpace(p.Name), "《》 "),
			Aliases:           cleanStringList(p.Aliases, 8),
			Inscription:       strings.Trim(strings.TrimSpace(p.Inscription), "《》 "),
			RevealedAtSegment: revCopy,
			Scope:             normalizeBatchAssetScope(p.Scope, "arc"),
			Description:       strings.TrimSpace(p.Description),
		})
	}
	for _, sc := range req.Scenes {
		if !sc.Approved || strings.TrimSpace(sc.Name) == "" {
			continue
		}
		if !sc.IsExisting {
			addedAssets++
		}
		if strings.TrimSpace(sc.ID) != "" {
			planSceneNamesByID[strings.TrimSpace(sc.ID)] = strings.TrimSpace(sc.Name)
		}
		incoming.Scenes = append(incoming.Scenes, NovelScene{
			ID:          strings.TrimSpace(sc.ID),
			Name:        strings.TrimSpace(sc.Name),
			Scope:       normalizeBatchAssetScope(sc.Scope, "arc"),
			Description: strings.TrimSpace(sc.Description),
		})
	}

	if mv := mergeBibleIntoNovelVault(&proj.Vault, incoming); mv != nil {
		proj.Vault = *mv
	}
	unblockDeletedAssetNames(proj, incoming)
	if len(redrawPropIDs) > 0 {
		for vi := range proj.Vault.Props {
			if redrawPropIDs[strings.ToLower(proj.Vault.Props[vi].ID)] {
				proj.Vault.Props[vi].RefSpecs = nil
			}
		}
	}

	// Write per-chapter LookAssignments, LookDirectives, Active*IDs, and EndState strictly for target schedules (#373, #386)
	rawBookContent := ""
	if strings.TrimSpace(req.BookID) != "" {
		if rawBook, err := loadNovelBookContent(req.BookID); err == nil {
			rawBookContent = rawBook
		}
	}
	appendUniqueID := func(list []string, seen map[string]bool, id string) []string {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return list
		}
		seen[id] = true
		return append(list, id)
	}
	containsAnyToken := func(corpus string, primary string, aliases []string) bool {
		if corpus == "" {
			return false
		}
		if p := strings.TrimSpace(primary); len([]rune(p)) >= 2 && strings.Contains(corpus, p) {
			return true
		}
		for _, al := range aliases {
			if a := strings.TrimSpace(al); len([]rune(a)) >= 2 && strings.Contains(corpus, a) {
				return true
			}
		}
		return false
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	appliedChapters := 0
	for _, cs := range req.ChapterSchedules {
		if cs.SegmentIndex < 0 {
			continue
		}
		lookAssign := map[string]string{}
		resolvedDirs := make([]ChapterLookDirective, 0, len(cs.Directives))
		activeCharSeen := map[string]bool{}
		activePropSeen := map[string]bool{}
		activeSceneSeen := map[string]bool{}
		var activeCharIDs, activePropIDs, activeSceneIDs []string

		for _, d := range cs.Directives {
			cName := firstStr(strings.TrimSpace(d.CharacterName), planCharNamesByID[strings.TrimSpace(d.CharacterID)])
			vc := matchVaultCharacter(&proj.Vault, d.CharacterID, cName, nil)
			if vc == nil {
				continue
			}
			activeCharIDs = appendUniqueID(activeCharIDs, activeCharSeen, vc.ID)
			wantLookKey := strings.ToLower(strings.TrimSpace(d.LookID))
			wantLabel := firstStr(strings.TrimSpace(d.LookLabel), planLookLabelByKey[vc.Name+"::"+wantLookKey])
			resolvedLk := resolveLookInCharacter(vc, wantLabel)
			if resolvedLk == nil {
				resolvedLk = resolveLookInCharacter(vc, d.LookID)
			}
			if resolvedLk == nil && len(vc.Looks) > 0 {
				resolvedLk = &vc.Looks[0]
			}
			lkID := ""
			lkLbl := wantLabel
			if resolvedLk != nil {
				lkID = resolvedLk.ID
				lkLbl = resolvedLk.Label
				lookAssign[vc.ID] = resolvedLk.ID
			}
			swID := ""
			if strings.TrimSpace(d.SwitchToLookID) != "" {
				swLbl := planLookLabelByKey[vc.Name+"::"+strings.ToLower(strings.TrimSpace(d.SwitchToLookID))]
				if swLk := resolveLookInCharacter(vc, firstStr(swLbl, d.SwitchToLookID)); swLk != nil {
					swID = swLk.ID
				}
			}
			resolvedDirs = append(resolvedDirs, ChapterLookDirective{
				CharacterID:    vc.ID,
				CharacterName:  vc.Name,
				LookID:         lkID,
				LookLabel:      lkLbl,
				SwitchToLookID: swID,
				SwitchTrigger:  strings.TrimSpace(d.SwitchTrigger),
				DeltaNote:      strings.TrimSpace(d.DeltaNote),
				Reason:         strings.TrimSpace(d.Reason),
			})
		}

		// Resolve explicit per-chapter propIds & sceneIds from schedule first (#410)
		for _, rawPID := range cs.PropIDs {
			pid := strings.TrimSpace(rawPID)
			if pid == "" {
				continue
			}
			pName := firstStr(planPropNamesByID[pid], pid)
			if vp := matchVaultProp(&proj.Vault, pid, pName, nil); vp != nil {
				activePropIDs = appendUniqueID(activePropIDs, activePropSeen, vp.ID)
			}
		}
		for _, rawSID := range cs.SceneIDs {
			sid := strings.TrimSpace(rawSID)
			if sid == "" {
				continue
			}
			sName := firstStr(planSceneNamesByID[sid], sid)
			if vs := matchVaultScene(&proj.Vault, sid, sName); vs != nil {
				activeSceneIDs = appendUniqueID(activeSceneIDs, activeSceneSeen, vs.ID)
			}
		}

		// Index active characters, props, and scenes appearing in this chapter for instant chapter-strip filtering (#386, #410)
		existing := findProjectChapterBySegment(proj, cs.SegmentIndex)
		segText := ""
		if meta != nil && cs.SegmentIndex < len(meta.Segments) && rawBookContent != "" {
			segSlice := sliceNovelBySegments(*meta, rawBookContent, cs.SegmentIndex, cs.SegmentIndex)
			segText = strings.TrimSpace(asString(segSlice["text"]))
		}
		var decompParts []string
		if existing != nil {
			if len(existing.DecomposedCharacters) > 0 {
				decompParts = append(decompParts, strings.Join(existing.DecomposedCharacters, " "))
			}
			if len(existing.DecomposedProps) > 0 {
				decompParts = append(decompParts, strings.Join(existing.DecomposedProps, " "))
			}
			if len(existing.DecomposedScenes) > 0 {
				decompParts = append(decompParts, strings.Join(existing.DecomposedScenes, " "))
			}
			for _, ep := range existing.Episodes {
				decompParts = append(decompParts, ep.Topic, ep.Angle, ep.OpeningHook, ep.SourceExcerpt, ep.Payoff)
			}
		}
		endCorpus := strings.TrimSpace(cs.EndState.Location + " " + cs.EndState.Summary + " " + strings.Join(cs.EndState.KeyProps, " "))
		fullChCorpus := segText + "\n" + endCorpus + "\n" + strings.Join(decompParts, " ")
		for _, vc := range proj.Vault.Characters {
			if containsAnyToken(fullChCorpus, vc.Name, vc.Aliases) {
				activeCharIDs = appendUniqueID(activeCharIDs, activeCharSeen, vc.ID)
			}
		}
		for _, vp := range proj.Vault.Props {
			if containsAnyToken(fullChCorpus, vp.Name, vp.Aliases) {
				activePropIDs = appendUniqueID(activePropIDs, activePropSeen, vp.ID)
			}
		}
		for _, vs := range proj.Vault.Scenes {
			if containsAnyToken(fullChCorpus, vs.Name, nil) {
				activeSceneIDs = appendUniqueID(activeSceneIDs, activeSceneSeen, vs.ID)
			}
		}

		chTitle := strings.TrimSpace(cs.ChapterTitle)
		if chTitle == "" && meta != nil && cs.SegmentIndex < len(meta.Segments) {
			chTitle = firstStr(strings.TrimSpace(meta.Segments[cs.SegmentIndex].Title), fmt.Sprintf("第 %d 章", cs.SegmentIndex+1))
		}
		if chTitle == "" {
			chTitle = fmt.Sprintf("第 %d 章", cs.SegmentIndex+1)
		}
		segIdxVal := cs.SegmentIndex
		es := cloneChapterContinuityState(&cs.EndState)

		if existing != nil {
			existing.LookAssignments = lookAssign
			existing.LookDirectives = resolvedDirs
			if len(activeCharIDs) > 0 {
				existing.ActiveCharacterIDs = activeCharIDs
			}
			if len(activePropIDs) > 0 {
				existing.ActivePropIDs = activePropIDs
			}
			if len(activeSceneIDs) > 0 {
				existing.ActiveSceneIDs = activeSceneIDs
			}
			if es != nil {
				existing.EndState = es
			}
			if existing.ChapterBible != nil {
				applyChapterLookScheduleToBible(existing.ChapterBible, existing)
			}
			existing.UpdatedAt = nowISO
		} else {
			proj.Chapters = append(proj.Chapters, NovelProjectChapter{
				ID:                 fmt.Sprintf("seg_%d", cs.SegmentIndex),
				Seq:                cs.SegmentIndex + 1,
				SegmentIndex:       &segIdxVal,
				Title:              chTitle,
				SliceLabel:         chTitle,
				Status:             "draft",
				ActiveCharacterIDs: activeCharIDs,
				ActivePropIDs:      activePropIDs,
				ActiveSceneIDs:     activeSceneIDs,
				LookAssignments:    lookAssign,
				LookDirectives:     resolvedDirs,
				EndState:           es,
				UpdatedAt:          nowISO,
			})
		}
		appliedChapters++
	}

	sort.SliceStable(proj.Chapters, func(i, j int) bool {
		return proj.Chapters[i].Seq < proj.Chapters[j].Seq
	})
	saved, err := s.saveNovelProjectDoc(proj)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"project":         saved,
		"appliedChapters": appliedChapters,
		"addedLooks":      addedLooks,
		"addedAssets":     addedAssets,
	}, nil
}

// ---------- Interactive AI Wardrobe Advisor Chat Endpoint (#384) ----------

type BatchBibleAdviseLookOp struct {
	CharacterID         string `json:"characterId,omitempty"`
	CharacterName       string `json:"characterName"`
	LookID              string `json:"lookId,omitempty"`
	Label               string `json:"label"`
	PeriodTag           string `json:"periodTag,omitempty"`
	Appearance          string `json:"appearance"`
	TriggerChapterIndex int    `json:"triggerChapterIndex"`
	BasisKind           string `json:"basisKind,omitempty"` // explicit | semantic
	TriggerQuote        string `json:"triggerQuote,omitempty"`
	Reason              string `json:"reason,omitempty"`
}

type BatchBibleAdviseDirectiveOp struct {
	SegmentIndex   int    `json:"segmentIndex"`
	CharacterID    string `json:"characterId,omitempty"`
	CharacterName  string `json:"characterName"`
	LookID         string `json:"lookId,omitempty"`
	LookLabel      string `json:"lookLabel,omitempty"`
	SwitchToLookID string `json:"switchToLookId,omitempty"`
	SwitchTrigger  string `json:"switchTrigger,omitempty"`
	DeltaNote      string `json:"deltaNote,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

type BatchBibleAdvisePatch struct {
	AddOrUpdateLooks []BatchBibleAdviseLookOp      `json:"addOrUpdateLooks,omitempty"`
	UpdateDirectives []BatchBibleAdviseDirectiveOp `json:"updateDirectives,omitempty"`
}

// POST /api/canvas/novel/bible/batch-advise
// Interactive AI Wardrobe Director chat inside the Cross-Chapter Bible Studio (#384).
// Evaluates both explicit text and visual-semantic outfit transitions (e.g. woodcutter village
// clothes -> martial/cultivation sect uniform) and optionally returns a structured patch users
// can apply to the Look cards in one click.
func (s *Server) canvasNovelBibleBatchAdvise(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var req struct {
		BookID         string                  `json:"bookId"`
		ProjectID      string                  `json:"projectId"`
		SegmentIndices []int                   `json:"segmentIndices"`
		Plan           *BatchBiblePlanPayload  `json:"plan"`
		History        []providers.ChatMessage `json:"history"`
		UserPrompt     string                  `json:"userPrompt"`
		ModelRef       string                  `json:"modelRef"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	userAsk := strings.TrimSpace(req.UserPrompt)
	if userAsk == "" {
		return nil, bad("请输入希望 AI 造型顾问解答或调整的问题")
	}

	var contextBuf strings.Builder
	bookID := strings.TrimSpace(req.BookID)
	var segs []int
	if req.Plan != nil && len(req.Plan.SegmentIndices) > 0 {
		segs = append(segs, req.Plan.SegmentIndices...)
	} else {
		segs = append(segs, req.SegmentIndices...)
	}
	sort.Ints(segs)

	if bookID != "" {
		if meta, err := loadNovelBookMeta(bookID); err == nil {
			contextBuf.WriteString(fmt.Sprintf("【小说书名】《%s》\n", meta.Title))
			if content, cErr := loadNovelBookContent(bookID); cErr == nil && len(segs) > 0 {
				budget := 6000 / len(segs)
				if budget > 1600 {
					budget = 1600
				}
				if budget < 600 {
					budget = 600
				}
				contextBuf.WriteString("【目标章节剧情摘录】\n")
				for _, segIdx := range segs {
					if segIdx < 0 || segIdx >= len(meta.Segments) {
						continue
					}
					seg := meta.Segments[segIdx]
					sl := sliceNovelBySegments(meta, content, segIdx, segIdx)
					txt := sampleChapterForBatchBible(asString(sl["text"]), budget)
					contextBuf.WriteString(fmt.Sprintf("- [segmentIndex=%d] 第%d章《%s》：%s\n", segIdx, segIdx+1, firstStr(seg.Title, fmt.Sprintf("第%d章", segIdx+1)), txt))
				}
			}
		}
	}

	if req.Plan != nil {
		contextBuf.WriteString("\n【当前画布的跨章造型与调度方案】\n")
		if req.Plan.EraSpec != "" {
			contextBuf.WriteString("- 年代与服制基准：" + req.Plan.EraSpec + "\n")
		}
		for _, ch := range req.Plan.Characters {
			var lkParts []string
			for _, ex := range ch.ExistingLooks {
				lkParts = append(lkParts, fmt.Sprintf("%s:%s(已有)", ex.ID, ex.Label))
			}
			for _, pl := range ch.ProposedLooks {
				tag := "新增"
				if !pl.Approved {
					tag = "未勾选"
				}
				lkParts = append(lkParts, fmt.Sprintf("%s:%s(%s/%s)", pl.ID, pl.Label, tag, firstStr(pl.BasisKind, "explicit")))
			}
			contextBuf.WriteString(fmt.Sprintf("- 人物 [%s] %s（%s）｜造型：%s\n", ch.ID, ch.Name, firstStr(ch.RoleTag, "角色"), strings.Join(lkParts, ", ")))
		}
		for _, cs := range req.Plan.ChapterSchedules {
			var dParts []string
			for _, d := range cs.Directives {
				s := fmt.Sprintf("%s用%s(%s)", d.CharacterName, firstStr(d.LookID, "look_1"), d.LookLabel)
				if d.SwitchToLookID != "" {
					s += fmt.Sprintf("→中途切%s(%s)", d.SwitchToLookID, d.SwitchTrigger)
				}
				if d.DeltaNote != "" {
					s += fmt.Sprintf("[微状态:%s]", d.DeltaNote)
				}
				dParts = append(dParts, s)
			}
			contextBuf.WriteString(fmt.Sprintf("- 第%d章(segmentIndex=%d)调度：%s\n", cs.SegmentIndex+1, cs.SegmentIndex, firstStr(strings.Join(dParts, "；"), "暂无")))
		}
	} else if proj := s.findExistingNovelProjectForBook(req.ProjectID, bookID, ""); proj != nil {
		if roster := formatVaultRosterForAnalyze(&proj.Vault); roster != "" {
			contextBuf.WriteString("\n" + roster)
		}
	}

	sysPrompt := `你是顶级国漫/动画影视的「服化造型与视觉连续性总监（AI Wardrobe Advisor）」。
你的职责是通过简洁、专业、直击痛点的中文对话，协助创作者审校和设计跨章节角色造型。

核心审美与视觉语义铁律（极重要）：
1. **看视觉语义，不只看字面**：小说原文往往不会专门交代“某人换了衣服”，但落到漫画/动画画面上，一旦发生**身份跃迁**（如开篇山村砍柴粗布短褂 → 拜入宗门杂役/弟子穿青衣门服）、**场合切换**（居家日常 → 正式大典/比武/赴宴/潜行夜探/远行）、**季节或年龄跨度**，如果不换装在视觉上就会极度违和！请主动站在观众和美术导演视角识别这类「视觉语义隐性换装（basisKind="semantic"）」。
2. **克制精简，区分真换装与微状态**：只对跨多镜/跨章的显著变化建议建独立造型；临时淋雨、沾泥、擦伤等直接作为 deltaNote 建议，替用户省定妆图成本。
3. **可直接输出一键采纳补丁（patch）**：如果你的建议包含具体的新增/修改造型，或调整某章角色造型调度，请同时填在 JSON 的 patch 字段里（无具体改动时 patch 留空对象即可），方便用户一键点击应用到卡片。
4. **自动判断意图（action）**：你必须根据用户输入自动区分两种模式：
   - "plan"（大范围跨章规划/重扫）：当用户要求**规划后续章节、重新规划/重新提取本章或多章的全部角色/道具/场景、切换整体年代/风格重做整批设定**时，输出 "action": "plan"（若用户明确提到具体章数如“规划后面5章”可填 "planSpanCount": 5，否则填 0 沿用当前界面所选章数），reply 给出一句简短确认，patch 留空。
   - "advise"（局部微调/排查/问答）：当用户针对已有角色调整某套造型、补充换装、修改单章调度、排查穿帮或普通咨询时，输出 "action": "advise"，并在 patch 中输出精准改动。

严格只输出一个 JSON 对象，不要包含 Markdown 代码块：
{
  "action": "advise|plan",
  "planSpanCount": 0,
  "reply": "给用户的清晰建议（分段分点，200字以内，说明为什么在视觉上需要这样安排）",
  "patch": {
    "addOrUpdateLooks": [
      {
        "characterId": "char_1",
        "characterName": "韩立",
        "lookId": "已有造型填原ID，新增填new_look_x或留空",
        "label": "造型简称如：七玄门青衣杂役",
        "periodTag": "适用阶段如：第3章入山后~第5章",
        "appearance": "完整静态服饰发型特征描述（保留同人五官骨相）",
        "triggerChapterIndex": 2,
        "basisKind": "semantic|explicit",
        "triggerQuote": "语义转折或原文依据（如：从山村砍柴进入七玄门成为杂役，视觉上应换为门派青衣）",
        "reason": "视觉导演理由（20字内）"
      }
    ],
    "updateDirectives": [
      {
        "segmentIndex": 2,
        "characterId": "char_1",
        "characterName": "韩立",
        "lookId": "look_1",
        "lookLabel": "村野粗布少年",
        "switchToLookId": "new_look_x",
        "switchTrigger": "拜入七玄门入山后切换青衣杂役服",
        "deltaNote": "",
        "reason": "身份从村野少年转为门派杂役"
      }
    ]
  }
}`

	msgs := make([]providers.ChatMessage, 0, len(req.History)+2)
	msgs = append(msgs, providers.ChatMessage{
		Role:    "user",
		Content: "以下是本次小说与当前跨章造型卡片的上下文，请作为我的专属服化造型顾问基于此回答：\n" + contextBuf.String(),
	})
	msgs = append(msgs, providers.ChatMessage{
		Role:    "assistant",
		Content: "明白，我已通读所选章节与当前造型卡片，请直接告诉我你想排查的视觉穿帮、想新增的造型，或让我主动给出视觉语义换装建议。",
	})
	// Keep last 8 turns of history to stay fast & focused
	histStart := 0
	if len(req.History) > 8 {
		histStart = len(req.History) - 8
	}
	for _, m := range req.History[histStart:] {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if (role == "user" || role == "assistant") && strings.TrimSpace(asString(m.Content)) != "" {
			msgs = append(msgs, providers.ChatMessage{Role: role, Content: strings.TrimSpace(asString(m.Content))})
		}
	}
	msgs = append(msgs, providers.ChatMessage{Role: "user", Content: userAsk})

	start := time.Now()
	llmCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   msgs,
		JSONMode:   true,
	})
	if err != nil {
		if ctx.Err() == context.Canceled {
			return nil, bad("已取消 AI 造型顾问请求")
		}
		if llmCtx.Err() == context.DeadlineExceeded {
			return nil, bad("AI 造型顾问响应超时（超过 90 秒），请尝试切换更快的文本模型重试")
		}
		return nil, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	cand := stripJSONCandidate(raw)

	var out struct {
		Action        string                 `json:"action"`
		PlanSpanCount int                    `json:"planSpanCount"`
		Reply         string                 `json:"reply"`
		Patch         *BatchBibleAdvisePatch `json:"patch"`
	}
	if uErr := json.Unmarshal([]byte(cand), &out); uErr != nil || strings.TrimSpace(out.Reply) == "" {
		// Graceful plain-text fallback so advisor NEVER fails even if a model replies in prose!
		out.Reply = firstStr(strings.TrimSpace(raw), "已完成分析，但未能解析为结构化补丁，请换个问法或再试一次。")
		out.Patch = nil
	}
	action := strings.ToLower(strings.TrimSpace(out.Action))
	if action != "plan" {
		action = "advise"
	}
	planSpan := out.PlanSpanCount
	if planSpan < 0 {
		planSpan = 0
	} else if planSpan > 100 {
		planSpan = 100
	}
	if action == "plan" || (out.Patch != nil && len(out.Patch.AddOrUpdateLooks) == 0 && len(out.Patch.UpdateDirectives) == 0) {
		out.Patch = nil
	}
	return map[string]any{
		"action":        action,
		"planSpanCount": planSpan,
		"reply":         strings.TrimSpace(out.Reply),
		"patch":         out.Patch,
		"model":         chatRes["model"],
		"elapsedMs":     time.Since(start).Milliseconds(),
	}, nil
}
