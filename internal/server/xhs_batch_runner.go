package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

// XHSBatchRunner executes persisted Xiaohongshu batch workflows in the Go
// backend so progress survives tab switches, pauses, network errors, and app
// restarts (#259).
type XHSBatchRunner struct {
	s            *Server
	mu           sync.Mutex
	active       map[string]context.CancelFunc
	pollInterval time.Duration
	parentCtx    context.Context
}

func newXHSBatchRunner(s *Server) *XHSBatchRunner {
	return &XHSBatchRunner{
		s:            s,
		active:       map[string]context.CancelFunc{},
		pollInterval: 250 * time.Millisecond,
		parentCtx:    context.Background(),
	}
}

func (r *XHSBatchRunner) SetParentContext(ctx context.Context) {
	if ctx == nil {
		return
	}
	r.mu.Lock()
	r.parentCtx = ctx
	r.mu.Unlock()
}

// RecoverOnStartup marks any batches left in "running" state from a previous
// process crash/quit as "paused_recovered" so the user can inspect and resume
// explicitly without silent background spending.
func (r *XHSBatchRunner) RecoverOnStartup() int {
	if r == nil || r.s == nil || r.s.DB == nil {
		return 0
	}
	docs, err := r.s.DB.ListDocs(xhsBatchDocKind, false)
	if err != nil {
		return 0
	}
	recovered := 0
	for _, doc := range docs {
		var b XHSBatchDoc
		if json.Unmarshal(doc.Data, &b) != nil {
			continue
		}
		if b.Status != "running" {
			continue
		}
		normalizeBatchDoc(&b)
		b.ID = doc.ID
		for i := range b.Items {
			switch b.Items[i].Status {
			case "planning":
				b.Items[i].Status = "pending"
			case "copywriting", "assembling":
				// Images already done; keep runId so resume picks up at copywriting/assembling.
				if b.Items[i].RunID != "" {
					b.Items[i].Status = "generating"
				} else {
					b.Items[i].Status = "pending"
				}
			}
		}
		b.Status = "paused_recovered"
		b.PauseReason = "上次运行中途退出，在途图片已自动尝试取回，点击「继续执行」可从断点无缝续跑"
		if err := r.saveDocLocked(&b); err == nil {
			recovered++
		}
	}
	return recovered
}

func (r *XHSBatchRunner) loadDoc(id string) (*XHSBatchDoc, error) {
	if r.s == nil || r.s.DB == nil {
		return nil, errors.New("数据库未就绪")
	}
	doc, err := r.s.DB.GetDoc(xhsBatchDocKind, id)
	if err != nil {
		return nil, err
	}
	if doc.Deleted {
		return nil, store.ErrNotFound
	}
	var b XHSBatchDoc
	if err := json.Unmarshal(doc.Data, &b); err != nil {
		return nil, fmt.Errorf("批次数据损坏：%w", err)
	}
	b.ID = doc.ID
	if b.CreatedAt == "" {
		b.CreatedAt = doc.CreatedAt
	}
	b.UpdatedAt = doc.UpdatedAt
	normalizeBatchDoc(&b)
	return &b, nil
}

func (r *XHSBatchRunner) saveDocLocked(b *XHSBatchDoc) error {
	normalizeBatchDoc(b)
	if b.ID == "" {
		b.ID = "xhsb_" + newShortID()
	}
	if strings.TrimSpace(b.Title) == "" {
		b.Title = firstStr(b.Persona.Name, b.Persona.Niche, "小红书批量任务")
	}
	b.UpdatedAt = store.Now()
	if b.CreatedAt == "" {
		b.CreatedAt = b.UpdatedAt
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	doc := store.Doc{
		ID:    b.ID,
		Kind:  xhsBatchDocKind,
		Name:  b.Title,
		Data:  raw,
		Dirty: false,
	}
	if err := r.s.DB.PutDoc(&doc); err != nil {
		return err
	}
	b.UpdatedAt = doc.UpdatedAt
	return nil
}

func (r *XHSBatchRunner) emitBatch(b *XHSBatchDoc) {
	if r.s == nil || b == nil {
		return
	}
	r.s.Emit("xhs_batch", r.summaryView(b))
}

type batchSummaryStats struct {
	Total       int `json:"total"`
	Enabled     int `json:"enabled"`
	Done        int `json:"done"`
	Partial     int `json:"partial"`
	Failed      int `json:"failed"`
	PlanReady   int `json:"planReady"`
	Pending     int `json:"pending"`
	TotalImages int `json:"totalImages"`
	DoneImages  int `json:"doneImages"`
}

func (r *XHSBatchRunner) computeStats(b *XHSBatchDoc) batchSummaryStats {
	st := batchSummaryStats{Total: len(b.Items)}
	for _, it := range b.Items {
		if !it.Enabled {
			continue
		}
		st.Enabled++
		st.TotalImages += it.ImageCount
		switch it.Status {
		case "done":
			st.Done++
		case "partial":
			st.Partial++
		case "failed", "copy_failed":
			st.Failed++
		case "plan_ready":
			st.PlanReady++
		case "pending":
			st.Pending++
		}
		if it.RunID != "" && r.s != nil && r.s.DB != nil {
			if imgs, err := r.s.DB.Images(it.RunID); err == nil {
				for _, im := range imgs {
					if im.Status == "done" {
						st.DoneImages++
					}
				}
			}
		}
	}
	return st
}

func batchOutputRelDir(b *XHSBatchDoc) string {
	if b == nil {
		return ""
	}
	folder := sanitizeName(firstNRunes(firstStr(b.Title, b.Persona.Name, "小红书批量笔记"), 24))
	if folder == "" {
		folder = "小红书批量笔记"
	}
	return filepath.ToSlash(filepath.Join("工作流", folder+"_"+strings.TrimPrefix(b.ID, "xhsb_")))
}

func (r *XHSBatchRunner) summaryView(b *XHSBatchDoc) map[string]any {
	relDir := batchOutputRelDir(b)
	out := map[string]any{
		"batch": b,
		"stats": r.computeStats(b),
	}
	if relDir != "" {
		out["outputRelDir"] = relDir
		out["outputDir"] = filepath.Join(settings.Get().WorksDir, filepath.FromSlash(relDir))
	}
	return out
}

func (r *XHSBatchRunner) isRunning(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.active[id]
	return ok
}

// Start creates or updates a batch doc and launches its runner goroutine.
func (r *XHSBatchRunner) Start(doc XHSBatchDoc) (*XHSBatchDoc, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if doc.ID != "" {
		if _, running := r.active[doc.ID]; running {
			return nil, bad("该批量任务正在运行中")
		}
		if existing, err := r.loadDoc(doc.ID); err == nil {
			// Merge incoming topic edits safely without dropping finished posts.
			doc.Items = MergeBatchTopicItems(existing.Items, doc.Items, clampBatchImageCount(doc.Persona.DefaultImageCount, 6))
			if doc.CreatedAt == "" {
				doc.CreatedAt = existing.CreatedAt
			}
			if !doc.CanaryApproved {
				doc.CanaryApproved = existing.CanaryApproved
			}
			if !doc.PlanApproved {
				doc.PlanApproved = existing.PlanApproved
			}
		}
	}
	normalizeBatchDoc(&doc)
	enabled := 0
	for _, it := range doc.Items {
		if it.Enabled && it.Topic != "" {
			enabled++
		}
	}
	if enabled == 0 {
		return nil, bad("请先至少启用 1 条有效选题")
	}
	if strings.TrimSpace(doc.VisualConfig.ModelRef) == "" {
		doc.VisualConfig.ModelRef = settings.Get().DefaultModel
	}
	if strings.TrimSpace(doc.VisualConfig.ModelRef) == "" {
		return nil, bad("请先选择生图模型")
	}
	if strings.HasPrefix(doc.VisualConfig.ModelRef, "site:") && (r.s.Site == nil || !r.s.Site.LoggedIn()) {
		return nil, site.ErrNotLoggedIn
	}

	doc.Status = "running"
	doc.PauseReason = ""
	if err := r.saveDocLocked(&doc); err != nil {
		return nil, err
	}
	r.launchLocked(doc.ID)
	copyDoc := doc
	go r.emitBatch(&copyDoc)
	return &copyDoc, nil
}

// Resume continues a paused/recovered/canary/plan_review batch from its exact checkpoint.
func (r *XHSBatchRunner) Resume(batchID string) (*XHSBatchDoc, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, running := r.active[batchID]; running {
		b, err := r.loadDoc(batchID)
		return b, err
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		return nil, err
	}
	if b.Status == "completed" {
		return b, nil
	}
	if b.Status == "paused_canary" {
		b.CanaryApproved = true
	}
	if b.Status == "paused_plan_review" {
		if b.GateMode == GatePlanEach {
			approvedOne := false
			if b.CurrentIndex >= 0 && b.CurrentIndex < len(b.Items) {
				curIt := &b.Items[b.CurrentIndex]
				if curIt.Enabled && curIt.Status == "plan_ready" && !curIt.PlanApproved {
					curIt.PlanApproved = true
					approvedOne = true
				}
			}
			if !approvedOne {
				for i := range b.Items {
					if b.Items[i].Enabled && b.Items[i].Status == "plan_ready" && !b.Items[i].PlanApproved {
						b.Items[i].PlanApproved = true
						break
					}
				}
			}
		} else {
			b.PlanApproved = true
			for i := range b.Items {
				if b.Items[i].Enabled && b.Items[i].Status == "plan_ready" {
					b.Items[i].PlanApproved = true
				}
			}
		}
	}
	// Reset transient error states on items that should retry on resume, and
	// invalidate any stale ResolvedStyle that is no longer compatible with the
	// current style strategy / pool / modelRef (#259).
	for i := range b.Items {
		if !b.Items[i].Enabled {
			continue
		}
		if (b.Items[i].Status == "failed" || b.Items[i].Status == "plan_ready" || b.Items[i].Status == "pending") && b.Items[i].ResolvedStyle != "" {
			if !r.isResolvedStyleValidForBatch(context.Background(), b, i) {
				b.Items[i].ResolvedStyle = ""
				b.Items[i].StyleReason = ""
				if b.Items[i].Status == "failed" {
					b.Items[i].RunID = ""
				}
			}
		}
		if (b.Status == "paused_error" || b.Status == "paused_recovered" || b.Status == "paused") && b.Items[i].Status == "failed" {
			if b.Items[i].RunID != "" {
				if _, doneCnt, _, _, _ := r.inspectRunImages(b.Items[i].RunID); doneCnt == 0 {
					b.Items[i].RunID = ""
				}
			}
			if len(b.Items[i].PlanSlides) > 0 {
				b.Items[i].Status = "plan_ready"
			} else {
				b.Items[i].Status = "pending"
			}
			b.Items[i].Error = ""
		}
	}
	b.Status = "running"
	b.PauseReason = ""
	if err := r.saveDocLocked(b); err != nil {
		return nil, err
	}
	r.launchLocked(b.ID)
	copyDoc := *b
	go r.emitBatch(&copyDoc)
	return &copyDoc, nil
}

// Pause gracefully pauses the batch without canceling already-submitted remote images.
func (r *XHSBatchRunner) Pause(batchID, reason string) (*XHSBatchDoc, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if cancel, ok := r.active[batchID]; ok {
		cancel()
		delete(r.active, batchID)
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		return nil, err
	}
	if b.Status == "running" || b.Status == "idle" {
		b.Status = "paused"
		b.PauseReason = firstStr(strings.TrimSpace(reason), "已手动暂停，已完成篇目与在途图片均已保留，可随时继续执行")
		if err := r.saveDocLocked(b); err != nil {
			return nil, err
		}
	}
	copyDoc := *b
	go r.emitBatch(&copyDoc)
	return &copyDoc, nil
}

// Cancel stops the batch and cancels any queued images in the current active topic run.
func (r *XHSBatchRunner) Cancel(batchID string) (*XHSBatchDoc, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if cancel, ok := r.active[batchID]; ok {
		cancel()
		delete(r.active, batchID)
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		return nil, err
	}
	for i := range b.Items {
		if b.Items[i].Status == "generating" && b.Items[i].RunID != "" && r.s.Jobs != nil {
			if imgs, err := r.s.DB.Images(b.Items[i].RunID); err == nil {
				for _, im := range imgs {
					if im.Status == "queued" || im.Status == "running" {
						_ = r.s.Jobs.Cancel(im.ID)
					}
				}
			}
		}
	}
	b.Status = "canceled"
	b.PauseReason = "已取消批次（此前已完成的笔记草稿均保留在作品 → 笔记中）"
	if err := r.saveDocLocked(b); err != nil {
		return nil, err
	}
	copyDoc := *b
	go r.emitBatch(&copyDoc)
	return &copyDoc, nil
}

// RetryTopic resets a specific topic at a chosen stage ("all" | "images" | "copy")
// and launches the runner to process it cleanly.
func (r *XHSBatchRunner) RetryTopic(batchID, topicID, stage string) (*XHSBatchDoc, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, running := r.active[batchID]; running {
		return nil, bad("请先暂停当前批跑任务，再对单篇执行局部重试")
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		return nil, err
	}
	found := -1
	for i := range b.Items {
		if b.Items[i].ID == topicID {
			found = i
			break
		}
	}
	if found < 0 {
		return nil, notFound("找不到对应选题条目")
	}
	it := &b.Items[found]
	it.Enabled = true
	it.Error = ""
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "copy":
		it.CopyResult = nil
		it.Status = "copy_failed"
	case "redraw":
		// Regenerate all images using the user's edited PlanSlides without discarding slides (#304).
		it.RunID = ""
		if len(it.PlanSlides) > 0 {
			it.Status = "plan_ready"
			it.PlanApproved = true
		} else {
			it.Status = "pending"
			it.PlanApproved = false
		}
	case "images":
		if len(it.PlanSlides) > 0 {
			it.Status = "partial"
			it.PlanApproved = true
		} else {
			it.Status = "pending"
		}
	default: // "all"
		it.PlanSlides = nil
		it.PlanApproved = false
		it.RunID = ""
		it.CopyResult = nil
		it.ResolvedStyle = ""
		it.StyleReason = ""
		it.Status = "pending"
	}
	// When retrying a single topic on an already completed/paused batch, allow it to run through.
	if b.Status == "completed" || b.Status == "canceled" || b.Status == "paused_error" || b.Status == "paused" || b.Status == "paused_recovered" || b.Status == "paused_canary" || b.Status == "paused_plan_review" {
		wasCanary := b.Status == "paused_canary"
		b.Status = "running"
		b.PauseReason = ""
		if b.GateMode == GateCanary && !wasCanary {
			b.CanaryApproved = true
		}
		if b.GateMode == GatePlanFirst {
			b.PlanApproved = true
		}
	}
	if err := r.saveDocLocked(b); err != nil {
		return nil, err
	}
	r.launchLocked(b.ID)
	copyDoc := *b
	go r.emitBatch(&copyDoc)
	return &copyDoc, nil
}

func (r *XHSBatchRunner) launchLocked(batchID string) {
	parent := r.parentCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	r.active[batchID] = cancel
	go r.runLoop(ctx, batchID)
}

func (r *XHSBatchRunner) runLoop(ctx context.Context, batchID string) {
	defer func() {
		r.mu.Lock()
		delete(r.active, batchID)
		r.mu.Unlock()
	}()

	for {
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		b, err := r.loadDoc(batchID)
		r.mu.Unlock()
		if err != nil || b.Status != "running" {
			return
		}

		// Gate 2 (plan_first): before plan approval, plan ALL enabled pending topics first.
		if b.GateMode == GatePlanFirst && !b.PlanApproved {
			nextIdx := r.findNextForPlanning(b)
			if nextIdx < 0 {
				r.mu.Lock()
				if cur, err := r.loadDoc(batchID); err == nil && cur.Status == "running" {
					cur.Status = "paused_plan_review"
					cur.PauseReason = "全部选题的分镜规划已完成，请审校修改每页分镜后点击「确认分镜并开始出图」"
					_ = r.saveDocLocked(cur)
					r.emitBatch(cur)
				}
				r.mu.Unlock()
				return
			}
			stop := r.stepPlanOnly(ctx, batchID, nextIdx)
			if stop {
				return
			}
			continue
		}

		nextIdx := r.findNextToExecute(b)
		if nextIdx < 0 {
			r.mu.Lock()
			if cur, err := r.loadDoc(batchID); err == nil && cur.Status == "running" {
				cur.Status = "completed"
				cur.PauseReason = ""
				_ = r.saveDocLocked(cur)
				r.emitBatch(cur)
			}
			r.mu.Unlock()
			return
		}

		// Gate 2 (plan_each): plan one topic's storyboard + on-image copy, then pause for review before drawing (#304).
		if b.GateMode == GatePlanEach && !b.Items[nextIdx].PlanApproved {
			if b.Items[nextIdx].Status == "pending" || len(b.Items[nextIdx].PlanSlides) == 0 {
				stop := r.stepPlanOnly(ctx, batchID, nextIdx)
				if stop {
					return
				}
			}
			r.mu.Lock()
			if cur, err := r.loadDoc(batchID); err == nil && cur.Status == "running" && cur.GateMode == GatePlanEach {
				if nextIdx < len(cur.Items) && cur.Items[nextIdx].Status == "plan_ready" && !cur.Items[nextIdx].PlanApproved {
					cur.Status = "paused_plan_review"
					cur.CurrentIndex = nextIdx
					cur.PauseReason = fmt.Sprintf("第 %d 篇分镜与画面文案已就绪，请审校修改后点击「确认分镜，开始出图」", nextIdx+1)
					_ = r.saveDocLocked(cur)
					r.emitBatch(cur)
					r.mu.Unlock()
					return
				}
			}
			r.mu.Unlock()
			continue
		}

		stop, completedTopic := r.processOneTopic(ctx, batchID, nextIdx)
		if stop {
			return
		}

		// Gate 2 (canary): after the first topic completes, pause for visual/copy inspection.
		if completedTopic {
			r.mu.Lock()
			cur, err := r.loadDoc(batchID)
			if err == nil && cur.Status == "running" && cur.GateMode == GateCanary && !cur.CanaryApproved {
				if r.findNextToExecute(cur) >= 0 {
					cur.Status = "paused_canary"
					cur.PauseReason = "首篇试跑已完成，请预览画风与文案效果；满意后点击「继续执行」自动跑完剩余选题"
					_ = r.saveDocLocked(cur)
					r.emitBatch(cur)
					r.mu.Unlock()
					return
				}
			}
			r.mu.Unlock()
		}
	}
}

func (r *XHSBatchRunner) findNextForPlanning(b *XHSBatchDoc) int {
	for i, it := range b.Items {
		if !it.Enabled || strings.TrimSpace(it.Topic) == "" {
			continue
		}
		if it.Status == "pending" || (it.Status == "plan_ready" && len(it.PlanSlides) == 0) {
			return i
		}
	}
	return -1
}

func (r *XHSBatchRunner) findNextToExecute(b *XHSBatchDoc) int {
	for i, it := range b.Items {
		if !it.Enabled || strings.TrimSpace(it.Topic) == "" {
			continue
		}
		switch it.Status {
		case "pending", "plan_ready", "generating", "partial", "copywriting", "copy_failed", "assembling":
			return i
		}
	}
	return -1
}

func (r *XHSBatchRunner) updateItem(batchID, topicID string, fn func(b *XHSBatchDoc, it *BatchTopicItem)) (*XHSBatchDoc, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.loadDoc(batchID)
	if err != nil {
		return nil, err
	}
	for i := range b.Items {
		if b.Items[i].ID == topicID {
			b.CurrentIndex = i
			fn(b, &b.Items[i])
			if err := r.saveDocLocked(b); err != nil {
				return nil, err
			}
			copyDoc := *b
			r.emitBatch(&copyDoc)
			return &copyDoc, nil
		}
	}
	return nil, notFound("选题条目不存在")
}

func (r *XHSBatchRunner) tripCircuitBreaker(batchID, topicID, errMsg string, itemStatus string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.loadDoc(batchID)
	if err != nil {
		return
	}
	for i := range b.Items {
		if b.Items[i].ID == topicID {
			if itemStatus != "" {
				b.Items[i].Status = itemStatus
			}
			b.Items[i].Error = errMsg
			break
		}
	}
	b.Status = "paused_error"
	b.PauseReason = errMsg
	_ = r.saveDocLocked(b)
	r.emitBatch(b)
}

func isCircuitBreakerError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, site.ErrNotLoggedIn) {
		return true
	}
	var ae *apiError
	if errors.As(err, &ae) {
		if ae.Status == http.StatusPaymentRequired || ae.Status == http.StatusUnauthorized || ae.Code == "insufficient_cash" || ae.Code == "asset_locked" || ae.Code == "site_model_required" {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	for _, kw := range []string{"余额不足", "insufficient", "not logged in", "未登录", "登录已过期", "付费", "asset_locked", "site_model_required", "已隐藏提示词", "402", "401"} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

func (r *XHSBatchRunner) stepPlanOnly(ctx context.Context, batchID string, idx int) (stop bool) {
	r.mu.Lock()
	b, err := r.loadDoc(batchID)
	r.mu.Unlock()
	if err != nil || idx >= len(b.Items) {
		return true
	}
	topicID := b.Items[idx].ID
	if _, err := r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, it *BatchTopicItem) {
		it.Status = "planning"
		it.Error = ""
		it.Attempts++
	}); err != nil {
		return true
	}

	slides, resolvedStyle, styleReason, err := r.planTopicSlides(ctx, b, idx)
	if ctx.Err() != nil {
		_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, it *BatchTopicItem) {
			if it.Status == "planning" {
				it.Status = "pending"
			}
		})
		return true
	}
	if err != nil {
		if isCircuitBreakerError(err) || b.OnError == OnErrorPause {
			r.tripCircuitBreaker(batchID, topicID, "分镜规划失败："+err.Error(), "failed")
			return true
		}
		_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, it *BatchTopicItem) {
			it.Status = "failed"
			it.Error = "分镜规划失败：" + err.Error()
		})
		return false
	}
	_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, it *BatchTopicItem) {
		it.PlanSlides = slides
		it.ResolvedStyle = resolvedStyle
		it.StyleReason = styleReason
		it.Status = "plan_ready"
		it.Error = ""
	})
	return false
}

func (r *XHSBatchRunner) processOneTopic(ctx context.Context, batchID string, idx int) (stop bool, completed bool) {
	r.mu.Lock()
	b, err := r.loadDoc(batchID)
	r.mu.Unlock()
	if err != nil || idx >= len(b.Items) {
		return true, false
	}
	it := b.Items[idx]
	topicID := it.ID

	// Invalidate stale ResolvedStyle if style strategy / pool / modelRef changed
	// or if the previously chosen style is unusable for the current model (#259).
	if it.ResolvedStyle != "" && !r.isResolvedStyleValidForBatch(ctx, b, idx) {
		b, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
			item.ResolvedStyle = ""
			item.StyleReason = ""
		})
		it = b.Items[idx]
	}

	// Step 1: Planning (skipped if already planned and slides + valid style exist).
	if len(it.PlanSlides) == 0 || it.ResolvedStyle == "" {
		// Fast path: slides already exist and the new style is deterministic
		// (single / pool_round_robin / styleOverride) -> update style without re-calling LLM.
		if len(it.PlanSlides) > 0 && it.ResolvedStyle == "" {
			if fixedStyle, styleReason, aiCands := r.resolveDeterministicStyle(ctx, b, idx); fixedStyle != "" && len(aiCands) == 0 {
				b, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
					item.ResolvedStyle = fixedStyle
					item.StyleReason = styleReason
					item.Error = ""
				})
				it = b.Items[idx]
			}
		}
	}
	if len(it.PlanSlides) == 0 || it.ResolvedStyle == "" {
		existingSlides := it.PlanSlides
		if _, err := r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
			item.Status = "planning"
			item.Error = ""
			item.Attempts++
		}); err != nil {
			return true, false
		}
		slides, resolvedStyle, styleReason, err := r.planTopicSlides(ctx, b, idx)
		if ctx.Err() != nil {
			_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
				if item.Status == "planning" {
					item.Status = "pending"
				}
			})
			return true, false
		}
		if err != nil {
			if isCircuitBreakerError(err) || b.OnError == OnErrorPause {
				r.tripCircuitBreaker(batchID, topicID, fmt.Sprintf("第 %d 篇分镜规划失败：%s", idx+1, err.Error()), "failed")
				return true, false
			}
			_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
				item.Status = "failed"
				item.Error = err.Error()
			})
			return false, false
		}
		if len(existingSlides) > 0 {
			slides = existingSlides
		}
		b, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
			item.PlanSlides = slides
			item.ResolvedStyle = resolvedStyle
			item.StyleReason = styleReason
			item.Status = "plan_ready"
			item.Error = ""
		})
		it = b.Items[idx]
	}

	// Step 2: Image generation (reuses existing runId if resuming or retrying partial).
	if it.Status != "copywriting" && it.Status != "copy_failed" && it.Status != "assembling" {
		b, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
			item.Status = "generating"
			item.Error = ""
		})
		it = b.Items[idx]

		runID, imgDone, imgFailed, imgErr, cbTrip := r.runTopicImages(ctx, b, idx)
		if ctx.Err() != nil {
			// Graceful pause: preserve runID & generating status for seamless resume.
			if runID != "" {
				_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
					item.RunID = runID
				})
			}
			return true, false
		}
		if runID != "" {
			b, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
				item.RunID = runID
			})
			it = b.Items[idx]
		}
		if cbTrip {
			itemSt := "failed"
			if imgDone > 0 {
				itemSt = "partial"
			}
			r.tripCircuitBreaker(batchID, topicID, fmt.Sprintf("第 %d 篇出图中断：%s", idx+1, imgErr), itemSt)
			return true, false
		}
		if imgDone == 0 {
			errMsg := firstStr(imgErr, "本篇全部配图生成失败")
			if b.OnError == OnErrorPause {
				r.tripCircuitBreaker(batchID, topicID, fmt.Sprintf("第 %d 篇出图失败：%s", idx+1, errMsg), "failed")
				return true, false
			}
			_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
				item.Status = "failed"
				item.Error = errMsg
			})
			return false, false
		}
		if imgFailed > 0 && b.OnError == OnErrorPause {
			r.tripCircuitBreaker(batchID, topicID, fmt.Sprintf("第 %d 篇有 %d 张配图失败（已完成 %d 张）：%s", idx+1, imgFailed, imgDone, imgErr), "partial")
			return true, false
		}
	}

	// Step 3: Copywriting (skipped if already generated unless cleared by RetryTopic).
	if it.CopyResult == nil || strings.TrimSpace(it.CopyResult.Content) == "" {
		b, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
			item.Status = "copywriting"
			item.Error = ""
		})
		it = b.Items[idx]

		copyRes, err := r.runTopicCopy(ctx, b, idx)
		if ctx.Err() != nil {
			return true, false
		}
		if err != nil {
			if isCircuitBreakerError(err) || b.OnError == OnErrorPause {
				r.tripCircuitBreaker(batchID, topicID, fmt.Sprintf("第 %d 篇文案生成失败：%s", idx+1, err.Error()), "copy_failed")
				return true, false
			}
			_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
				item.Status = "copy_failed"
				item.Error = err.Error()
			})
			return false, false
		}
		b, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
			item.CopyResult = copyRes
			item.Error = ""
		})
		it = b.Items[idx]
	}

	// Step 4: Assemble finished post draft.
	b, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
		item.Status = "assembling"
	})
	it = b.Items[idx]

	postID, hasPartialImgs, err := r.assembleTopicPost(b, it)
	if err != nil {
		if b.OnError == OnErrorPause {
			r.tripCircuitBreaker(batchID, topicID, fmt.Sprintf("第 %d 篇组装笔记失败：%s", idx+1, err.Error()), "failed")
			return true, false
		}
		_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
			item.Status = "failed"
			item.Error = err.Error()
		})
		return false, false
	}

	finalStatus := "done"
	if hasPartialImgs {
		finalStatus = "partial"
	}
	_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
		item.PostID = postID
		item.Status = finalStatus
		if finalStatus == "done" {
			item.Error = ""
		}
	})
	return false, true
}

// isStyleCodeUsableForModel mirrors executeGenerate's protected-resource gate
// (#162) so AI auto-selection and style-pool validation never pick a style that
// is locked or requires a website model when running on a BYOK/local model.
func (r *XHSBatchRunner) isStyleCodeUsableForModel(ctx context.Context, code, modelRef string) bool {
	clean := strings.TrimSpace(code)
	if clean == "" {
		return false
	}
	if r.s != nil {
		clean = r.s.resolveOwnCode(ctx, "style", clean)
	}
	isSite := strings.HasPrefix(strings.TrimSpace(modelRef), "site:")
	if r.s != nil {
		if prot, meta := r.s.inspectProtectedResource(ctx, "style", clean); prot {
			if !isSite {
				return false
			}
			if !meta.Known || (!meta.Unlocked && !meta.IsMine) {
				return false
			}
		}
	}
	return true
}

func (r *XHSBatchRunner) eligibleStyles(ctx context.Context, modelRef string) []resources.Style {
	p := r.s.Pack()
	var snap communityCatalogSnapshot
	if r.s != nil {
		snap = r.s.communityCatalog(ctx, false)
	}
	all := mergedCanvasStyles(p, snap)
	isSite := strings.HasPrefix(strings.TrimSpace(modelRef), "site:")
	var out []resources.Style
	for _, st := range all {
		if isCanvasStyleLocked(st) {
			continue
		}
		// Non-site models cannot use prompt-hidden / site-model-only / exclusive / community styles
		// unless the user owns a local copy that resolves outside protected resources.
		if !isSite && (st.PromptHidden || st.SiteModelOnly || st.Source == "exclusive" || st.Source == "community") && !st.IsMine {
			continue
		}
		if !r.isStyleCodeUsableForModel(ctx, st.Number, modelRef) {
			continue
		}
		out = append(out, st)
	}
	return out
}

func (r *XHSBatchRunner) isResolvedStyleValidForBatch(ctx context.Context, b *XHSBatchDoc, idx int) bool {
	if b == nil || idx < 0 || idx >= len(b.Items) {
		return false
	}
	it := b.Items[idx]
	cur := strings.TrimSpace(it.ResolvedStyle)
	if cur == "" {
		return false
	}
	if !r.isStyleCodeUsableForModel(ctx, cur, b.VisualConfig.ModelRef) {
		return false
	}
	if ov := strings.TrimSpace(it.StyleOverride); ov != "" {
		return strings.EqualFold(cur, ov)
	}
	pool := cleanStylePool(b.StylePool)
	if len(pool) == 0 {
		pool = cleanStylePool(b.Persona.StylePool)
	}
	switch NormalizeStyleStrategy(b.StyleStrategy) {
	case StyleStrategySingle:
		want := strings.TrimSpace(firstStr(b.VisualConfig.Style1, b.Persona.DefaultStyle))
		if want != "" && !strings.EqualFold(cur, want) {
			return false
		}
		return true
	case StyleStrategyPoolRoundRobin, StyleStrategyPoolAI:
		if len(pool) > 0 {
			for _, id := range pool {
				if strings.EqualFold(id, cur) {
					return true
				}
			}
			return false
		}
		return true
	default: // ai_auto
		return true
	}
}

func (r *XHSBatchRunner) enabledOrdinal(b *XHSBatchDoc, idx int) int {
	ord := 0
	for i := 0; i < idx && i < len(b.Items); i++ {
		if b.Items[i].Enabled {
			ord++
		}
	}
	return ord
}

func (r *XHSBatchRunner) resolveDeterministicStyle(ctx context.Context, b *XHSBatchDoc, idx int) (code, reason string, aiCandidates []resources.Style) {
	it := b.Items[idx]
	if it.ResolvedStyle != "" && r.isResolvedStyleValidForBatch(ctx, b, idx) {
		return it.ResolvedStyle, it.StyleReason, nil
	}
	if it.StyleOverride != "" {
		return it.StyleOverride, "选题指定画风", nil
	}
	eligible := r.eligibleStyles(ctx, b.VisualConfig.ModelRef)
	byCode := map[string]resources.Style{}
	for _, st := range eligible {
		byCode[strings.ToUpper(strings.TrimSpace(st.Number))] = st
	}
	fallbackStyle := firstStr(b.VisualConfig.Style1, b.Persona.DefaultStyle)
	if fallbackStyle == "" && len(eligible) > 0 {
		fallbackStyle = eligible[0].Number
	}
	if fallbackStyle == "" {
		fallbackStyle = "FA-002"
	}

	pool := cleanStylePool(b.StylePool)
	if len(pool) == 0 {
		pool = cleanStylePool(b.Persona.StylePool)
	}

	switch NormalizeStyleStrategy(b.StyleStrategy) {
	case StyleStrategyPoolRoundRobin:
		if len(pool) > 0 {
			pick := pool[r.enabledOrdinal(b, idx)%len(pool)]
			return pick, "风格池顺序轮换", nil
		}
		return fallbackStyle, "默认统一画风", nil

	case StyleStrategyPoolAI:
		if len(pool) == 0 {
			return fallbackStyle, "默认统一画风", nil
		}
		var usableCands []resources.Style
		var allPoolCands []resources.Style
		for _, id := range pool {
			st, ok := byCode[strings.ToUpper(id)]
			if !ok {
				st = resources.Style{Number: id, NameZh: id}
			}
			allPoolCands = append(allPoolCands, st)
			if r.isStyleCodeUsableForModel(ctx, id, b.VisualConfig.ModelRef) {
				usableCands = append(usableCands, st)
			}
		}
		if len(usableCands) > 0 {
			return "", "AI 风格池优选", usableCands
		}
		return "", "AI 风格池优选", allPoolCands

	case StyleStrategyAIAuto:
		query := strings.TrimSpace(b.Persona.Niche + " " + it.Topic + " " + it.Angle)
		recs := recommendCanvasStylesLocally(query, eligible, 12)
		var cands []resources.Style
		seen := map[string]bool{}
		for _, rec := range recs {
			if st, ok := byCode[strings.ToUpper(rec.ID)]; ok && !seen[strings.ToUpper(st.Number)] {
				seen[strings.ToUpper(st.Number)] = true
				cands = append(cands, st)
			}
		}
		if len(cands) == 0 {
			for i := 0; i < len(eligible) && i < 12; i++ {
				cands = append(cands, eligible[i])
			}
		}
		if len(cands) == 0 && len(eligible) > 0 {
			return eligible[0].Number, "AI 按选题自动推荐", nil
		}
		return "", "AI 按选题自动推荐", cands

	default: // single
		return fallbackStyle, "整批统一画风", nil
	}
}

func (r *XHSBatchRunner) planTopicSlides(ctx context.Context, b *XHSBatchDoc, idx int) ([]BatchSlidePlan, string, string, error) {
	it := b.Items[idx]
	count := clampBatchImageCount(it.ImageCount, b.Persona.DefaultImageCount)
	fixedStyle, styleReason, aiCands := r.resolveDeterministicStyle(ctx, b, idx)
	ipSpecs, _ := splitBatchRefs(b)
	hasIPRefs := len(ipSpecs) > 0
	ipMode := NormalizeIPRefMode(firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode))
	useIPPlanning := hasIPRefs && ipMode != IPRefModeNone

	var sys strings.Builder
	sys.WriteString("你是资深小红书图文视觉策划师。请根据博主身份、单篇选题和目标图片张数，规划一套结构清晰、可直接生图的小红书多图分镜。\n")
	sys.WriteString("硬性要求：\n")
	sys.WriteString(fmt.Sprintf("1. 必须严格规划 %d 页分镜：第 1 页为高点击封面（role=cover），中间页为核心干货/步骤/对比（role=body），最后一页（张数>=3时）为总结清单或互动引导（role=summary）。\n", count))
	sys.WriteString("2. 每页提供：title（页标题，<=12字）、theme（具体画面视觉描述，包含构图、主体与关键元素，30~70字）、text（画面上要呈现的精炼短文字，封面突出主标题，内容页1~2句要点）。\n")
	sys.WriteString("3. 所有画面描述必须紧扣博主身份与本篇选题，避免空洞套话。\n")
	nextRule := 4
	if useIPPlanning {
		switch ipMode {
		case IPRefModeAll:
			sys.WriteString(fmt.Sprintf("%d. 本博主配有固定 IP 形象参考图且策略为「每页出镜」：请为每页设置 useRef=true、refReason（12字内理由），并在每页 theme 中自然安排该 IP 形象的动作或表情。\n", nextRule))
		case IPRefModeCoverSummary:
			sys.WriteString(fmt.Sprintf("%d. 本博主配有固定 IP 形象参考图且策略为「仅封面与结尾出镜」：封面（cover）与结尾（summary）页请设 useRef=true 并在 theme 中安排 IP 出镜；其余中间干货页设 useRef=false 且 theme 不要强行画人物，专注信息/物件/场景可视化，每页附 12 字内 refReason。\n", nextRule))
		default: // auto
			sys.WriteString(fmt.Sprintf("%d. 本博主配有固定 IP 形象参考图，请你按每页内容智能决定是否传入 IP 参考图（输出 useRef: true/false 与 12 字内 refReason）：封面主视觉、情绪体验/情景互动/试吃测评、结尾引导页优先设 useRef=true（在 theme 中自然写入 IP 形象动作）；纯数据对比表、食材/清单罗列、步骤图解或特写物件页请设 useRef=false（theme 不要强行塞人物，保持信息构图清爽）。\n", nextRule))
		}
		nextRule++
	}
	if len(aiCands) > 0 {
		sys.WriteString(fmt.Sprintf("%d. 你必须从下方「可选画风候选列表」中为本篇挑选 1 个最贴合的 style 编号（整篇所有页共用这 1 个画风），并用 15 字内写出 styleReason。\n", nextRule))
	}
	sys.WriteString("严格只输出一个 JSON 对象，不要包含 Markdown 代码块或任何额外解释：\n")
	if useIPPlanning {
		sys.WriteString(`{"style":"画风编号(如有候选)","styleReason":"选择理由","slides":[{"role":"cover","title":"封面","theme":"画面描述","text":"画面文字","useRef":true,"refReason":"封面IP出镜吸睛"}]}`)
	} else {
		sys.WriteString(`{"style":"画风编号(如有候选)","styleReason":"选择理由","slides":[{"role":"cover","title":"封面","theme":"画面描述","text":"画面文字"}]}`)
	}

	var user strings.Builder
	if b.Persona.Name != "" || b.Persona.Niche != "" {
		user.WriteString("【博主身份】" + firstStr(b.Persona.Niche, b.Persona.Name) + "\n")
	}
	if b.Persona.Audience != "" {
		user.WriteString("【目标受众】" + b.Persona.Audience + "\n")
	}
	if b.Persona.Tone != "" {
		user.WriteString("【表达口吻】" + b.Persona.Tone + "\n")
	}
	if b.Persona.Taboos != "" {
		user.WriteString("【避雷/禁忌】" + b.Persona.Taboos + "\n")
	}
	if useIPPlanning {
		ipDesc := strings.TrimSpace(b.Persona.IPDescription)
		if ipDesc == "" {
			var parts []string
			for _, sp := range ipSpecs {
				if note := strings.TrimSpace(sp.Note); note != "" {
					parts = append(parts, note)
				} else if lbl := strings.TrimSpace(sp.Label); lbl != "" {
					parts = append(parts, lbl)
				}
			}
			ipDesc = strings.Join(parts, "；")
		}
		if ipDesc == "" {
			ipDesc = fmt.Sprintf("已上传 %d 张固定博主 IP 角色参考图", len(ipSpecs))
		}
		user.WriteString(fmt.Sprintf("【固定 IP 形象参考图】%s（共 %d 张，出镜策略：%s）\n", ipDesc, len(ipSpecs), ipMode))
	}
	user.WriteString("【本篇选题】" + it.Topic + "\n")
	if it.Angle != "" {
		user.WriteString("【切入角度】" + it.Angle + "\n")
	}
	user.WriteString(fmt.Sprintf("【目标配图张数】%d 张（比例 %s）\n", count, firstStr(b.VisualConfig.Ratio, "3:4")))
	if len(aiCands) > 0 {
		user.WriteString("\n【可选画风候选列表（只能从中选 1 个编号）】\n")
		for _, st := range aiCands {
			name := canvasStyleDisplayName(st)
			if name == "" {
				name = st.Number
			}
			user.WriteString(fmt.Sprintf("- %s：%s\n", st.Number, name))
		}
	}

	modelRef := strings.TrimSpace(b.CopyConfig.ModelRef)
	chatRes, err := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   modelRef,
		Scene:      "canvas",
		Capability: "text",
		System:     sys.String(),
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, "", "", err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	var parsed struct {
		Style       string           `json:"style"`
		StyleReason string           `json:"styleReason"`
		Slides      []BatchSlidePlan `json:"slides"`
	}
	cand := stripJSONCandidate(raw)
	_ = json.Unmarshal([]byte(cand), &parsed)

	// Normalize slide count strictly to requested imageCount.
	var slides []BatchSlidePlan
	for i, sl := range parsed.Slides {
		theme := strings.TrimSpace(sl.Theme)
		if theme == "" {
			theme = strings.TrimSpace(sl.Title)
		}
		if theme == "" {
			continue
		}
		role := strings.TrimSpace(sl.Role)
		if role == "" {
			if i == 0 {
				role = "cover"
			} else if count >= 3 && i == count-1 {
				role = "summary"
			} else {
				role = "body"
			}
		}
		slides = append(slides, BatchSlidePlan{
			Index:     len(slides),
			Role:      role,
			Title:     strings.TrimSpace(sl.Title),
			Theme:     theme,
			Text:      strings.TrimSpace(sl.Text),
			Layout:    strings.TrimSpace(sl.Layout),
			UseRef:    sl.UseRef,
			RefReason: strings.TrimSpace(sl.RefReason),
		})
		if len(slides) >= count {
			break
		}
	}
	for len(slides) < count {
		i := len(slides)
		role := "body"
		title := fmt.Sprintf("要点 %d", i)
		theme := fmt.Sprintf("围绕「%s」展开第 %d 个关键可视化要点画面", it.Topic, i)
		text := fmt.Sprintf("要点 %d", i)
		if i == 0 {
			role = "cover"
			title = "封面"
			theme = fmt.Sprintf("小红书高点击手绘封面：%s，画面主题鲜明、信息层级清晰", it.Topic)
			text = firstNRunes(it.Topic, 18)
		} else if count >= 3 && i == count-1 {
			role = "summary"
			title = "总结清单"
			theme = fmt.Sprintf("围绕「%s」的总结清单与收藏提醒视觉页", it.Topic)
			text = "收藏这份清单，下次直接抄作业"
		}
		slides = append(slides, BatchSlidePlan{
			Index: i,
			Role:  role,
			Title: title,
			Theme: theme,
			Text:  text,
		})
	}
	slides = applyIPRefModeToSlides(slides, ipMode, hasIPRefs)

	resolvedStyle := fixedStyle
	resolvedReason := styleReason
	if resolvedStyle == "" && len(aiCands) > 0 {
		aiPick := strings.TrimSpace(parsed.Style)
		for _, st := range aiCands {
			if strings.EqualFold(st.Number, aiPick) {
				resolvedStyle = st.Number
				if strings.TrimSpace(parsed.StyleReason) != "" {
					resolvedReason = strings.TrimSpace(parsed.StyleReason)
				}
				break
			}
		}
		if resolvedStyle == "" {
			// Deterministic fallback within candidates (pool or unlocked catalog).
			resolvedStyle = aiCands[r.enabledOrdinal(b, idx)%len(aiCands)].Number
		}
	}
	if resolvedStyle == "" {
		resolvedStyle = firstStr(b.VisualConfig.Style1, b.Persona.DefaultStyle, "FA-002")
	}
	return slides, resolvedStyle, resolvedReason, nil
}

// refreshFailedImageForRetry updates a failed/canceled image's persisted jobs.Spec
// with the batch's latest IP reference images, per-slide useRef setting, and visual
// config before Jobs.Retry re-enqueues it (#275).
func (r *XHSBatchRunner) refreshFailedImageForRetry(b *XHSBatchDoc, it BatchTopicItem, im store.Image) {
	if r.s == nil || r.s.DB == nil {
		return
	}
	var spec jobs.Spec
	if len(im.Meta) > 0 {
		_ = json.Unmarshal(im.Meta, &spec)
	}
	ipSpecs, globalSpecs := splitBatchRefs(b)
	hasIPRefs := len(ipSpecs) > 0

	var sl BatchSlidePlan
	if im.Idx >= 0 && im.Idx < len(it.PlanSlides) {
		sl = it.PlanSlides[im.Idx]
	}
	var slideSpecs []generateItemRef
	if slideShouldUseIPRef(b, sl, im.Idx, len(it.PlanSlides), hasIPRefs) {
		slideSpecs = append(slideSpecs, ipSpecs...)
	}
	if len(globalSpecs) > 0 {
		slideSpecs = append(slideSpecs, globalSpecs...)
	}
	resolvedRefs, refDir, _ := resolveItemRefsAndDirective(nil, nil, generateItem{RefSpecs: slideSpecs}, "")
	spec.Refs = resolvedRefs

	basePrompt := stripRefDirectiveBlock(firstStr(spec.Prompt, im.Prompt))
	if refDir != "" {
		spec.Prompt = strings.TrimSpace(basePrompt + "\n\n" + refDir)
	} else {
		spec.Prompt = basePrompt
	}

	if mRef := strings.TrimSpace(b.VisualConfig.ModelRef); mRef != "" {
		spec.ModelRef = mRef
	}
	if ratio := firstStr(b.VisualConfig.Ratio, b.Persona.DefaultRatio); ratio != "" {
		spec.Ratio = ratio
	}
	if res := strings.TrimSpace(b.VisualConfig.Resolution); res != "" {
		spec.Resolution = res
	}
	if q := strings.TrimSpace(b.VisualConfig.Quality); q != "" {
		spec.Quality = q
	}
	if spec.SiteBody != nil {
		if rawTheme, ok := spec.SiteBody["theme"].(string); ok && strings.TrimSpace(rawTheme) != "" {
			cleanTheme := stripRefDirectiveBlock(rawTheme)
			if refDir != "" {
				spec.SiteBody["theme"] = strings.TrimSpace(cleanTheme + "\n\n" + refDir)
			} else {
				spec.SiteBody["theme"] = cleanTheme
			}
		}
		if rawP, ok := spec.SiteBody["prompt"].(string); ok && strings.TrimSpace(rawP) != "" {
			cleanP := stripRefDirectiveBlock(rawP)
			if refDir != "" {
				spec.SiteBody["prompt"] = strings.TrimSpace(cleanP + "\n\n" + refDir)
			} else {
				spec.SiteBody["prompt"] = cleanP
			}
		}
		if spec.Ratio != "" {
			spec.SiteBody["ratio"] = spec.Ratio
		}
		if spec.Resolution != "" {
			spec.SiteBody["resolution"] = spec.Resolution
		}
		if len(spec.Refs) == 0 {
			delete(spec.SiteBody, "referenceImages")
			delete(spec.SiteBody, "refImage")
		}
	}

	updatedMeta, err := json.Marshal(spec)
	if err != nil {
		return
	}
	_ = r.s.DB.UpdateImage(im.ID, map[string]any{
		"prompt": spec.Prompt,
		"meta":   json.RawMessage(updatedMeta),
	})
}

func (r *XHSBatchRunner) runTopicImages(ctx context.Context, b *XHSBatchDoc, idx int) (runID string, doneCnt, failedCnt int, lastErr string, cbTrip bool) {
	it := b.Items[idx]
	runID = it.RunID

	if runID != "" {
		imgs, err := r.s.DB.Images(runID)
		if err == nil && len(imgs) > 0 {
			existingDone := 0
			existingActive := 0
			for _, im := range imgs {
				switch im.Status {
				case "done":
					existingDone++
				case "queued", "running":
					existingActive++
				}
			}
			// If zero images completed in the old run, discard it and create a fresh
			// run with the latest config, prompts, styles, and IP reference images (#275).
			if existingDone == 0 && existingActive == 0 {
				runID = ""
			} else {
				hasActive := existingActive > 0
				for _, im := range imgs {
					if im.Status == "failed" || im.Status == "canceled" {
						r.refreshFailedImageForRetry(b, it, im)
						if r.s.Jobs != nil {
							if rErr := r.s.Jobs.Retry(im.ID); rErr == nil {
								hasActive = true
							}
						}
					}
				}
				if !hasActive {
					return r.inspectRunImages(runID)
				}
				return r.waitForRunImages(ctx, runID)
			}
		} else {
			runID = ""
		}
	}

	// Build generateRequest from the topic's pinned planSlides and resolvedStyle.
	// Deliver IP/character reference images strictly per slide according to sl.UseRef (#273).
	ipSpecs, globalSpecs := splitBatchRefs(b)
	hasIPRefs := len(ipSpecs) > 0
	items := make([]generateItem, 0, len(it.PlanSlides))
	for sIdx, sl := range it.PlanSlides {
		layout := firstStr(sl.Layout, b.VisualConfig.Layout, b.Persona.DefaultLayout)
		ratio := firstStr(b.VisualConfig.Ratio, b.Persona.DefaultRatio, "3:4")
		mode := firstStr(b.VisualConfig.Mode, "graphic-text")
		extra := ""
		if b.VisualConfig.Whitespace != "" {
			extra = "留白程度：" + b.VisualConfig.Whitespace
		}
		var slideSpecs []generateItemRef
		if slideShouldUseIPRef(b, sl, sIdx, len(it.PlanSlides), hasIPRefs) {
			slideSpecs = append(slideSpecs, ipSpecs...)
		}
		if len(globalSpecs) > 0 {
			slideSpecs = append(slideSpecs, globalSpecs...)
		}
		var slideRefs []string
		for _, sp := range slideSpecs {
			if p := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)); p != "" {
				slideRefs = append(slideRefs, p)
			}
		}
		items = append(items, generateItem{
			Theme:    sl.Theme,
			Text:     sl.Text,
			Style:    it.ResolvedStyle,
			Style2:   b.VisualConfig.Style2,
			Layout:   layout,
			Color:    b.VisualConfig.Color,
			Tone:     b.VisualConfig.Tone,
			Mood:     b.VisualConfig.Mood,
			Ratio:    ratio,
			Mode:     mode,
			Extra:    extra,
			Refs:     slideRefs,
			RefSpecs: slideSpecs,
		})
	}

	topicSub := sanitizeName(firstNRunes(firstStr(it.Topic, fmt.Sprintf("笔记%02d", it.Index+1)), 22))
	if topicSub == "" {
		topicSub = fmt.Sprintf("笔记%02d", it.Index+1)
	}
	req := generateRequest{
		Mode:            "canvas",
		Title:           firstNRunes(it.Topic, 36),
		OriginalRequest: it.Topic,
		ModelRef:        b.VisualConfig.ModelRef,
		Resolution:      firstStr(b.VisualConfig.Resolution, "1k"),
		Quality:         b.VisualConfig.Quality,
		Confirmed:       true,
		GroupID:         b.ID,
		GroupTitle:      firstStr(b.Title, b.Persona.Name, "小红书批量笔记"),
		OutputRelDir:    batchOutputRelDir(b),
		OutputSubDir:    fmt.Sprintf("%02d_%s", it.Index+1, topicSub),
		// Leave top-level Refs empty so executeGenerate never leaks IP refs onto useRef=false slides.
		Items: items,
	}

	res, err := r.s.executeGenerate(ctx, req)
	if err != nil {
		return "", 0, len(items), err.Error(), isCircuitBreakerError(err)
	}
	if runObj, ok := res["run"].(*store.Run); ok && runObj != nil {
		runID = runObj.ID
	}
	if runID == "" {
		return "", 0, len(items), "提交生图任务未返回 runId", false
	}
	// Persist runID checkpoint immediately so crash/restart never double-submits.
	_, _ = r.updateItem(b.ID, it.ID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
		item.RunID = runID
	})
	return r.waitForRunImages(ctx, runID)
}

func (r *XHSBatchRunner) inspectRunImages(runID string) (string, int, int, string, bool) {
	imgs, err := r.s.DB.Images(runID)
	if err != nil {
		return runID, 0, 1, err.Error(), false
	}
	doneCnt, failedCnt := 0, 0
	lastErr := ""
	cbTrip := false
	for _, im := range imgs {
		switch im.Status {
		case "done":
			doneCnt++
		case "failed", "canceled":
			failedCnt++
			if im.Error != "" {
				lastErr = im.Error
				if isCircuitBreakerError(errors.New(im.Error)) {
					cbTrip = true
				}
			}
		}
	}
	return runID, doneCnt, failedCnt, lastErr, cbTrip
}

func (r *XHSBatchRunner) waitForRunImages(ctx context.Context, runID string) (string, int, int, string, bool) {
	interval := r.pollInterval
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		imgs, err := r.s.DB.Images(runID)
		if err != nil {
			return runID, 0, 1, err.Error(), false
		}
		active := 0
		for _, im := range imgs {
			if im.Status == "queued" || im.Status == "running" {
				active++
			}
		}
		if active == 0 {
			return r.inspectRunImages(runID)
		}
		select {
		case <-ctx.Done():
			return runID, 0, 0, "", false
		case <-ticker.C:
		}
	}
}

func (r *XHSBatchRunner) runTopicCopy(ctx context.Context, b *XHSBatchDoc, idx int) (*BatchCopyResult, error) {
	it := b.Items[idx]
	slides := make([]canvasCopySlideItem, 0, len(it.PlanSlides))
	for _, sl := range it.PlanSlides {
		slides = append(slides, canvasCopySlideItem{
			Theme:  sl.Theme,
			Text:   sl.Text,
			Style:  it.ResolvedStyle,
			Layout: firstStr(sl.Layout, b.VisualConfig.Layout),
			Ratio:  firstStr(b.VisualConfig.Ratio, "3:4"),
		})
	}
	var reqParts []string
	if b.Persona.Niche != "" || b.Persona.Name != "" {
		reqParts = append(reqParts, "博主身份："+firstStr(b.Persona.Niche, b.Persona.Name))
	}
	if b.Persona.Audience != "" {
		reqParts = append(reqParts, "目标粉丝："+b.Persona.Audience)
	}
	if b.Persona.Taboos != "" {
		reqParts = append(reqParts, "写作禁忌："+b.Persona.Taboos)
	}
	if it.Angle != "" {
		reqParts = append(reqParts, "切入角度："+it.Angle)
	}
	if strings.TrimSpace(b.CopyConfig.Requirement) != "" {
		reqParts = append(reqParts, strings.TrimSpace(b.CopyConfig.Requirement))
	}

	res, err := r.s.executeCanvasCopy(ctx, canvasCopyRequest{
		Platform:    firstStr(b.CopyConfig.Platform, "xiaohongshu"),
		Tone:        firstStr(b.CopyConfig.Tone, b.Persona.Tone, "干货种草"),
		Title:       it.Topic,
		Requirement: strings.Join(reqParts, "\n"),
		ModelRef:    b.CopyConfig.ModelRef,
		SkillIDs:    b.CopyConfig.SkillIDs,
		Items:       slides,
	})
	if err != nil {
		return nil, err
	}

	var titles []string
	if rawTitles, ok := res["titles"].([]string); ok {
		titles = rawTitles
	}
	var tags []string
	if rawTags, ok := res["tags"].([]string); ok {
		tags = rawTags
	}
	activeTitle := it.Topic
	if len(titles) > 0 && strings.TrimSpace(titles[0]) != "" {
		activeTitle = strings.TrimSpace(titles[0])
	}
	return &BatchCopyResult{
		Platform:    firstStr(asString(res["platform"]), b.CopyConfig.Platform, "xiaohongshu"),
		Titles:      titles,
		ActiveTitle: activeTitle,
		Content:     strings.TrimSpace(asString(res["content"])),
		Tags:        tags,
		Model:       asString(res["model"]),
	}, nil
}

func (r *XHSBatchRunner) assembleTopicPost(b *XHSBatchDoc, it BatchTopicItem) (string, bool, error) {
	if it.RunID == "" {
		return "", false, errors.New("缺少生图记录 runId")
	}
	imgs, err := r.s.DB.Images(it.RunID)
	if err != nil {
		return "", false, err
	}
	var refs []postImageRef
	hasFailed := false
	for _, im := range imgs {
		if im.Status == "done" && im.Path != "" {
			refs = append(refs, postImageRef{RunID: it.RunID, ImageID: im.ID})
		} else if im.Status == "failed" || im.Status == "canceled" {
			hasFailed = true
		}
	}
	if len(refs) == 0 {
		return "", hasFailed, errors.New("没有可用的已完成图片")
	}

	req := postAssembleRequest{
		PostID:   it.PostID,
		CanvasID: b.CanvasID,
		NodeID:   b.NodeID,
		BatchID:  b.ID,
		TopicID:  it.ID,
		Platform: firstStr(b.CopyConfig.Platform, "xiaohongshu"),
		Images:   refs,
	}
	if it.CopyResult != nil {
		req.Copy = &struct {
			Titles      []string `json:"titles"`
			ActiveTitle string   `json:"activeTitle"`
			Content     string   `json:"content"`
			Tags        []string `json:"tags"`
		}{
			Titles:      it.CopyResult.Titles,
			ActiveTitle: it.CopyResult.ActiveTitle,
			Content:     it.CopyResult.Content,
			Tags:        it.CopyResult.Tags,
		}
	}
	view, _, err := r.s.assemblePost(req)
	if err != nil {
		return "", hasFailed, err
	}
	return view.ID, hasFailed, nil
}
