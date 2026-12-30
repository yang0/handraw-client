package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

type batchReplanRequest struct {
	OnlyMissing          bool                  `json:"onlyMissing"`
	PreserveLocked       bool                  `json:"preserveLocked,omitempty"`       // keep locked slides verbatim, replan unlocked slots (#835)
	LockedSlides         map[string][]int      `json:"lockedSlides,omitempty"`         // optional live unsaved lock indices per topicId (#835)
	TargetImageCount     int                   `json:"targetImageCount,omitempty"`     // optional global in-place page count override (1..20) (#835)
	EpisodeCounts        map[string]int        `json:"episodeCounts,omitempty"`        // optional per-episode page count overrides (#835)
	FormatStrategy       string                `json:"formatStrategy,omitempty"`       // optional in-place formatStrategy override (#835)
	CustomLayoutStrategy *CustomLayoutStrategy `json:"customLayoutStrategy,omitempty"` // optional in-place custom layout strategy (#835)
	StoryboardStrategy   *StoryboardStrategy   `json:"storyboardStrategy,omitempty"`   // structured progressive storyboard strategy (#835)
	PlanSkillIDs         *[]string             `json:"planSkillIds,omitempty"`         // optional in-place storyboard skills (#835)
	RequestID            string                `json:"requestId"`
	Stop                 bool                  `json:"stop"`
	UpdatedAt            string                `json:"updatedAt"`
	Direction            string                `json:"direction"`
	Workflow             *XHSBatchDoc          `json:"workflow,omitempty"`
}

func (s *Server) canvasBatchReplan(_ http.ResponseWriter, req *http.Request) (any, error) {
	var in batchReplanRequest
	if err := decode(req, &in); err != nil {
		return nil, err
	}
	r := s.xhsBatch()
	id := req.PathValue("id")
	if in.Stop {
		r.mu.Lock()
		defer r.mu.Unlock()
		if in.RequestID == "" || r.replans[id] != in.RequestID {
			return nil, conflict("未找到本次规划任务")
		}
		r.active[id]()
		delete(r.active, id)
		return map[string]bool{"stopped": true}, nil
	}
	b, err := r.replanAll(req.Context(), id, in)
	if errors.Is(err, context.Canceled) {
		return map[string]bool{"stopped": true}, nil
	}
	if err != nil {
		return nil, err
	}
	r.emitBatch(b)
	return r.summaryView(b), nil
}

// Single-page jobs may run together, but their late results must never be bound
// to pages of a replacement storyboard. Called with mu held; release after unlock.
func (r *XHSBatchRunner) trackSingleOpLocked(id string) func() {
	if r.singleOps == nil {
		r.singleOps = make(map[string]int)
	}
	r.singleOps[id]++
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.singleOps[id]--
		if r.singleOps[id] == 0 {
			delete(r.singleOps, id)
		}
	}
}

// Apply the current director settings to a private copy only. Never import
// output bindings, task states or approvals from the client.
func applyReplanInputs(b, workflow *XHSBatchDoc, onlyMissing bool) error {
	if workflow == nil {
		return nil
	}
	if workflow.ID != b.ID || workflow.WorkflowKind != WorkflowKindNovelPromo ||
		len(workflow.Items) != len(b.Items) {
		return conflict("工作流篇目已变化，请先同步篇目再重新规划")
	}
	for i, src := range workflow.Items {
		it := &b.Items[i]
		if src.ID != it.ID || strings.TrimSpace(src.Topic) == "" {
			return conflict("工作流篇目已变化，请先同步篇目再重新规划")
		}
		it.Enabled = src.Enabled
		if !src.Enabled || (onlyMissing && len(it.PlanSlides) > 0) {
			continue
		}
		it.Topic, it.SourceLabel, it.SourceExcerpt = src.Topic, src.SourceLabel, src.SourceExcerpt
		it.Angle, it.OpeningHook, it.Payoff = src.Angle, src.OpeningHook, src.Payoff
		it.Cliffhanger, it.Suspense = src.Cliffhanger, src.Suspense
		it.ImageCount, it.ImageCountAuto, it.StyleOverride = src.ImageCount, src.ImageCountAuto, src.StyleOverride
	}
	b.Persona, b.FormatStrategy = workflow.Persona, workflow.FormatStrategy
	if workflow.CustomLayoutStrategy != nil {
		b.CustomLayoutStrategy = NormalizeCustomLayoutStrategy(workflow.CustomLayoutStrategy)
	}
	if workflow.StoryboardStrategy != nil {
		b.StoryboardStrategy = NormalizeStoryboardStrategy(workflow.StoryboardStrategy)
	}
	b.StyleStrategy, b.StylePool = workflow.StyleStrategy, workflow.StylePool
	b.VisualConfig, b.CopyConfig = workflow.VisualConfig, workflow.CopyConfig
	b.PlanSkillIDs = workflow.PlanSkillIDs
	if workflow.NovelBible != nil {
		b.NovelBible = workflow.NovelBible
	}
	normalizeBatchDoc(b)
	return nil
}

// applyReplanStrategyOverrides applies optional in-place controls submitted directly
// from the progressive storyboard planning modal (#835).
func applyReplanStrategyOverrides(b *XHSBatchDoc, in batchReplanRequest) {
	if strings.TrimSpace(in.FormatStrategy) != "" {
		b.FormatStrategy = NormalizeFormatStrategy(in.FormatStrategy)
	}
	if in.CustomLayoutStrategy != nil {
		b.CustomLayoutStrategy = NormalizeCustomLayoutStrategy(in.CustomLayoutStrategy)
	}
	if in.StoryboardStrategy != nil {
		b.StoryboardStrategy = NormalizeStoryboardStrategy(in.StoryboardStrategy)
		// Apply textDensity shorthand onto global comic lettering flags when explicitly chosen
		switch b.StoryboardStrategy.TextDensity {
		case "none":
			f := false
			b.VisualConfig.ComicNarration = &f
			b.VisualConfig.ComicBubble = &f
		case "minimal":
			f := false
			t := true
			b.VisualConfig.ComicNarration = &f
			b.VisualConfig.ComicBubble = &t
		case "full":
			t := true
			b.VisualConfig.ComicNarration = &t
			b.VisualConfig.ComicBubble = &t
		}
	}
	if in.PlanSkillIDs != nil {
		cleaned := make([]string, 0, len(*in.PlanSkillIDs))
		for _, sid := range *in.PlanSkillIDs {
			if sid = strings.TrimSpace(sid); sid != "" {
				cleaned = append(cleaned, sid)
			}
		}
		b.PlanSkillIDs = cleaned
	}
	globalCnt := in.TargetImageCount
	if globalCnt <= 0 && b.StoryboardStrategy != nil && b.StoryboardStrategy.TargetImageCount > 0 {
		globalCnt = b.StoryboardStrategy.TargetImageCount
	}
	for i := range b.Items {
		it := &b.Items[i]
		if !it.Enabled || (in.OnlyMissing && len(it.PlanSlides) > 0) {
			continue
		}
		if ec, ok := in.EpisodeCounts[it.ID]; ok && ec >= 1 && ec <= 20 {
			it.ImageCount = ec
			it.ImageCountAuto = false
		} else if globalCnt >= 1 && globalCnt <= 20 {
			it.ImageCount = globalCnt
			it.ImageCountAuto = false
		}
	}
	normalizeBatchDoc(b)
}

func buildLockedSlidesDirectionSuffix(slides []BatchSlidePlan) (string, map[int]BatchSlidePlan) {
	lockedMap := make(map[int]BatchSlidePlan)
	var lines []string
	for j, sl := range slides {
		if !sl.Locked {
			continue
		}
		lockedMap[j] = sl
		lines = append(lines, fmt.Sprintf("- P%d [已锁定，严禁改动，角色=%s] %s：%s",
			j+1,
			strings.Join(sl.CharacterIDs, ","),
			firstStr(strings.TrimSpace(sl.Title), fmt.Sprintf("第%d镜", j+1)),
			firstNRunes(slideUnifiedTheme(sl), 160),
		))
	}
	if len(lockedMap) == 0 {
		return "", nil
	}
	var sb strings.Builder
	sb.WriteString("\n【已锁定分镜锚点（严禁修改这些页码的剧情内容；你只需重新构思未锁定页码，并确保未锁定页与前后已锁定页在剧情因果、时间线与角色造型上自然衔接）】\n")
	sb.WriteString(strings.Join(lines, "\n"))
	return sb.String(), lockedMap
}

func (r *XHSBatchRunner) replanAll(ctx context.Context, id string, in batchReplanRequest) (*XHSBatchDoc, error) {
	r.mu.Lock()
	if r.active[id] != nil || r.singleOps[id] > 0 {
		r.mu.Unlock()
		return nil, conflict("当前工作流正在执行，请等任务结束后再重新规划")
	}
	b, err := r.loadDoc(id)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	if b.WorkflowKind != WorkflowKindNovelPromo || b.Status == "running" || b.UpdatedAt != in.UpdatedAt {
		r.mu.Unlock()
		return nil, conflict("工作流状态已变化，请刷新分镜审片台后再试")
	}
	// Reserve this batch without persisting a running state or starting the
	// generation loop. Pause/Cancel may release it before this call unwinds.
	ctx, cancel := context.WithCancel(ctx)
	released := false
	if r.replans == nil {
		r.replans = make(map[string]string)
	}
	r.replans[id] = in.RequestID
	r.active[id] = func() {
		released = true
		delete(r.replans, id)
		cancel()
	}
	r.mu.Unlock()
	defer func() {
		cancel()
		r.mu.Lock()
		if !released {
			delete(r.replans, id)
			delete(r.active, id)
		}
		r.mu.Unlock()
	}()

	if err := applyReplanInputs(b, in.Workflow, in.OnlyMissing); err != nil {
		return nil, err
	}
	applyReplanStrategyOverrides(b, in)

	var indices []int
	for i, it := range b.Items {
		if !it.Enabled || (in.OnlyMissing && len(it.PlanSlides) > 0) {
			continue
		}
		switch it.VideoStatus {
		case "planning", "tts", "rendering":
			return nil, conflict("请等视频合成结束后再重新规划")
		}
		for _, im := range r.resolveTopicSlideImages(it) {
			if im != nil && (im.Status == "queued" || im.Status == "running") {
				return nil, conflict("请等在途图片完成后再重新规划")
			}
		}
		indices = append(indices, i)
	}
	if len(indices) == 0 {
		if in.OnlyMissing {
			return nil, conflict("已有完整分镜，请直接进入审片台")
		}
		return nil, bad("请先启用至少一篇内容")
	}
	for ordinal, idx := range indices {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		it := &b.Items[idx]
		if len(indices) > 1 {
			r.s.Emit("xhs_batch", map[string]any{"replan": map[string]any{
				"id": id, "requestId": in.RequestID, "current": ordinal + 1, "total": len(indices),
			}})
		}

		isAuto := it.ImageCountAuto && (b.StoryboardStrategy == nil || b.StoryboardStrategy.TargetImageCount <= 0)
		var lockedMap map[int]BatchSlidePlan
		effDirection := strings.TrimSpace(in.Direction)
		if in.PreserveLocked && len(it.PlanSlides) > 0 {
			if reqLocked, ok := in.LockedSlides[it.ID]; ok {
				for _, li := range reqLocked {
					if li >= 0 && li < len(it.PlanSlides) {
						it.PlanSlides[li].Locked = true
					}
				}
			}
			var lockedSuffix string
			lockedSuffix, lockedMap = buildLockedSlidesDirectionSuffix(it.PlanSlides)
			// If every single slide is locked and imageCount unchanged (or auto mode), skip replanning this episode.
			if len(lockedMap) == len(it.PlanSlides) && (isAuto || len(it.PlanSlides) == it.ImageCount) {
				continue
			}
			if lockedSuffix != "" {
				if effDirection != "" {
					effDirection += "\n" + lockedSuffix
				} else {
					effDirection = lockedSuffix
				}
			}
		}

		slides, style, reason, err := r.planNovelPromoSlidesWithDirection(ctx, b, idx, effDirection)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, bad(fmt.Sprintf("第 %d 篇 · %v", idx+1, err))
		}
		if isAuto {
			if len(slides) == 0 {
				return nil, bad(fmt.Sprintf("第 %d 篇未返回有效分镜，请重试或更换文字模型。", idx+1))
			}
		} else if len(slides) != it.ImageCount {
			return nil, bad(fmt.Sprintf("第 %d 篇需要 %d 镜，实际返回 %d 镜。请重试或更换文字模型。", idx+1, it.ImageCount, len(slides)))
		}
		// Preserve locked slides verbatim when PreserveLocked is enabled; preserve page lettering switches otherwise.
		hasPreservedImages := false
		for j := range slides {
			if lockedSlide, ok := lockedMap[j]; ok {
				lockedSlide.Index = j
				slides[j] = lockedSlide
				if strings.TrimSpace(lockedSlide.ImageID) != "" {
					hasPreservedImages = true
				}
				continue
			}
			if j < len(it.PlanSlides) {
				slides[j].ComicNarration = it.PlanSlides[j].ComicNarration
				slides[j].ComicBubble = it.PlanSlides[j].ComicBubble
			}
		}
		it.PlanSlides, it.ResolvedStyle, it.StyleReason = slides, style, reason
		if isAuto {
			it.ImageCount = len(slides)
		}
		it.Status, it.PlanApproved, it.Error = "plan_ready", false, ""
		if !hasPreservedImages {
			it.RunID = ""
		}
		it.PostID, it.CopyResult = "", nil
		it.VideoStatus, it.VideoError, it.VideoPath, it.SubtitlePath, it.VideoDurationSec = "", "", "", "", 0
		it.Attempts++
	}
	b.CurrentIndex, b.PlanApproved = indices[0], false
	b.RunQuotaRemaining, b.RunQuotaTarget, b.RunQuotaCompleted, b.AutopilotStage = 0, 0, 0, ""
	b.Status, b.PauseReason = "paused_plan_review", "分镜已就绪，请审阅后再出图"

	r.mu.Lock()
	defer r.mu.Unlock()
	current, err := r.loadDoc(id)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if current.UpdatedAt != in.UpdatedAt {
		return nil, conflict("规划期间工作流已被修改，已保留最新内容，请刷新后重试")
	}
	if err := r.saveDocLocked(b); err != nil {
		return nil, err
	}
	return b, nil
}
