package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

type batchReplanRequest struct {
	OnlyMissing bool         `json:"onlyMissing"`
	RequestID   string       `json:"requestId"`
	Stop        bool         `json:"stop"`
	UpdatedAt   string       `json:"updatedAt"`
	Direction   string       `json:"direction"`
	Workflow    *XHSBatchDoc `json:"workflow,omitempty"`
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
		it.ImageCount, it.StyleOverride = src.ImageCount, src.StyleOverride
	}
	b.Persona, b.FormatStrategy = workflow.Persona, workflow.FormatStrategy
	b.StyleStrategy, b.StylePool = workflow.StyleStrategy, workflow.StylePool
	b.VisualConfig, b.CopyConfig = workflow.VisualConfig, workflow.CopyConfig
	b.PlanSkillIDs = workflow.PlanSkillIDs
	if workflow.NovelBible != nil {
		b.NovelBible = workflow.NovelBible
	}
	normalizeBatchDoc(b)
	return nil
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
		slides, style, reason, err := r.planNovelPromoSlidesWithDirection(ctx, b, idx, strings.TrimSpace(in.Direction))
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, bad(fmt.Sprintf("第 %d 篇 · %v", idx+1, err))
		}
		if len(slides) != it.ImageCount {
			return nil, bad(fmt.Sprintf("第 %d 篇需要 %d 镜，实际返回 %d 镜。请重试或更换文字模型。", idx+1, it.ImageCount, len(slides)))
		}
		// Preserve page-level lettering switches. Old images/posts remain in
		// Works, but must not count as completed renders of the new script.
		for j := range slides {
			if j < len(it.PlanSlides) {
				slides[j].ComicNarration = it.PlanSlides[j].ComicNarration
				slides[j].ComicBubble = it.PlanSlides[j].ComicBubble
			}
		}
		it.PlanSlides, it.ResolvedStyle, it.StyleReason = slides, style, reason
		it.Status, it.PlanApproved, it.Error = "plan_ready", false, ""
		it.RunID, it.PostID, it.CopyResult = "", "", nil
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
