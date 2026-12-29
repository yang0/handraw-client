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
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/prompt"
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
	singleOps    map[string]int // concurrent single-page operations outside active
	replans      map[string]string // batch ID → current replan request ID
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
		b.AutopilotStage = ""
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
	r.s.videoTasks.recoverInterrupted(&b)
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
		if r.s != nil && r.s.DB != nil {
			resolved := r.resolveTopicSlideImages(it)
			for _, im := range resolved {
				if im != nil && im.Status == "done" {
					st.DoneImages++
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
	fallback := "小红书批量笔记"
	novelTitle := ""
	if NormalizeWorkflowKind(b.WorkflowKind) == WorkflowKindNovelPromo {
		fallback = "小说漫画推文"
		if b.NovelBible != nil {
			novelTitle = strings.TrimSpace(b.NovelBible.Title)
		}
	}
	folder := sanitizeName(firstNRunes(firstStr(b.Title, novelTitle, b.Persona.Name, fallback), 24))
	if folder == "" {
		folder = fallback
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
			if doc.WorkflowKind == "" {
				doc.WorkflowKind = existing.WorkflowKind
			}
			if doc.FormatStrategy == "" {
				doc.FormatStrategy = existing.FormatStrategy
			}
			if doc.CustomLayoutStrategy == nil && existing.CustomLayoutStrategy != nil {
				doc.CustomLayoutStrategy = existing.CustomLayoutStrategy.Clone()
			}
			if doc.StoryboardStrategy == nil && existing.StoryboardStrategy != nil {
				cp := *existing.StoryboardStrategy
				doc.StoryboardStrategy = &cp
			}
			if doc.NovelBible == nil && existing.NovelBible != nil {
				doc.NovelBible = existing.NovelBible
			}
			if doc.PlanSkillIDs == nil && len(existing.PlanSkillIDs) > 0 {
				doc.PlanSkillIDs = existing.PlanSkillIDs
			}
		}
	}
	doc.StoryboardStrategy = NormalizeStoryboardStrategy(doc.StoryboardStrategy)
	if doc.StoryboardStrategy != nil {
		switch doc.StoryboardStrategy.TextDensity {
		case "none":
			f := false
			doc.VisualConfig.ComicNarration = &f
			doc.VisualConfig.ComicBubble = &f
		case "minimal":
			f := false
			t := true
			doc.VisualConfig.ComicNarration = &f
			doc.VisualConfig.ComicBubble = &t
		case "full":
			t := true
			doc.VisualConfig.ComicNarration = &t
			doc.VisualConfig.ComicBubble = &t
		}
	}
	normalizeBatchDoc(&doc)
	if doc.NovelAutopilot != nil && doc.NovelAutopilot.Enabled && doc.NovelAutopilot.BookID != "" {
		if doc.NovelAutopilot.UseSegmentQueue {
			doc.NovelAutopilot.BookExhausted = len(doc.NovelAutopilot.SegmentQueue) == 0
		} else if meta, mErr := loadNovelBookMeta(doc.NovelAutopilot.BookID); mErr == nil {
			doc.NovelAutopilot.BookExhausted = doc.NovelAutopilot.NextStartRune >= meta.TotalRunes
		}
	}
	enabled := 0
	for _, it := range doc.Items {
		if it.Enabled && it.Topic != "" {
			enabled++
		}
	}
	if enabled == 0 && !r.canAutoSliceMoreNovel(&doc) {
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
	if styles, layouts := collectXHSBatchResources(&doc, "", false); len(styles) > 0 || len(layouts) > 0 {
		pfCtx := r.parentCtx
		if pfCtx == nil {
			pfCtx = context.Background()
		}
		if lockErr := r.s.preflightLockedResources(pfCtx, styles, layouts); lockErr != nil {
			return nil, lockErr
		}
	}

	// Clear any leftover quota when explicitly starting a regular batch run.
	doc.RunQuotaTarget = 0
	doc.RunQuotaRemaining = 0
	doc.RunQuotaCompleted = 0
	doc.AutopilotStage = ""
	doc.Status = "running"
	doc.PauseReason = ""
	doc.PauseErrorCode = ""
	doc.PauseErrorExtra = nil
	doc.LastErrorCode = ""
	doc.LastErrorExtra = nil
	if err := r.saveDocLocked(&doc); err != nil {
		return nil, err
	}
	r.launchLocked(doc.ID)
	copyDoc := doc
	go r.emitBatch(&copyDoc)
	return &copyDoc, nil
}

// StartAutopilot syncs the latest batch configuration & items and launches a
// quota-bounded continuous run of exact `count` episodes/posts (#336).
func (r *XHSBatchRunner) StartAutopilot(doc XHSBatchDoc, count int) (*XHSBatchDoc, error) {
	if count < 1 {
		return nil, bad("连做篇数至少为 1 篇")
	}
	if count > 50 {
		count = 50
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if doc.ID != "" {
		if _, running := r.active[doc.ID]; running {
			return nil, bad("该批量任务正在运行中，请先暂停后再设置连做篇数")
		}
		if existing, err := r.loadDoc(doc.ID); err == nil {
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
			if doc.WorkflowKind == "" {
				doc.WorkflowKind = existing.WorkflowKind
			}
			if doc.FormatStrategy == "" {
				doc.FormatStrategy = existing.FormatStrategy
			}
			if doc.CustomLayoutStrategy == nil && existing.CustomLayoutStrategy != nil {
				doc.CustomLayoutStrategy = existing.CustomLayoutStrategy.Clone()
			}
			if doc.NovelBible == nil && existing.NovelBible != nil {
				doc.NovelBible = existing.NovelBible
			} else if doc.NovelBible != nil && existing.NovelBible != nil {
				doc.NovelBible = mergeIncrementalNovelBible(existing.NovelBible, doc.NovelBible)
			}
			if doc.PlanSkillIDs == nil && len(existing.PlanSkillIDs) > 0 {
				doc.PlanSkillIDs = existing.PlanSkillIDs
			}
			if doc.VideoConfig == nil && existing.VideoConfig != nil {
				cp := *existing.VideoConfig
				doc.VideoConfig = &cp
			}
			if !doc.AutoRenderVideo && existing.AutoRenderVideo {
				doc.AutoRenderVideo = true
			}
			if doc.NovelAutopilot == nil && existing.NovelAutopilot != nil {
				cp := *existing.NovelAutopilot
				doc.NovelAutopilot = &cp
			} else if doc.NovelAutopilot != nil && existing.NovelAutopilot != nil &&
				doc.NovelAutopilot.BookID != "" && doc.NovelAutopilot.BookID == existing.NovelAutopilot.BookID {
				if existing.NovelAutopilot.NextStartRune > doc.NovelAutopilot.NextStartRune {
					doc.NovelAutopilot.NextStartRune = existing.NovelAutopilot.NextStartRune
					doc.NovelAutopilot.BookExhausted = existing.NovelAutopilot.BookExhausted
					doc.NovelAutopilot.LastSliceStartRune = existing.NovelAutopilot.LastSliceStartRune
					doc.NovelAutopilot.LastSliceEndRune = existing.NovelAutopilot.LastSliceEndRune
					doc.NovelAutopilot.LastSliceLabel = existing.NovelAutopilot.LastSliceLabel
				}
			}
		}
	}

	normalizeBatchDoc(&doc)

	// Reset previously failed items so starting a new autopilot round retries them cleanly.
	for i := range doc.Items {
		if !doc.Items[i].Enabled {
			continue
		}
		if doc.Items[i].Status == "failed" || doc.Items[i].Status == "copy_failed" {
			if doc.Items[i].Status == "failed" {
				if len(doc.Items[i].PlanSlides) > 0 {
					doc.Items[i].Status = "plan_ready"
				} else {
					doc.Items[i].Status = "pending"
				}
			}
			doc.Items[i].Error = ""
		}
	}

	if doc.NovelAutopilot != nil && doc.NovelAutopilot.Enabled && doc.NovelAutopilot.BookID != "" {
		if doc.NovelAutopilot.UseSegmentQueue {
			doc.NovelAutopilot.BookExhausted = len(doc.NovelAutopilot.SegmentQueue) == 0
		} else if meta, mErr := loadNovelBookMeta(doc.NovelAutopilot.BookID); mErr == nil {
			doc.NovelAutopilot.BookExhausted = doc.NovelAutopilot.NextStartRune >= meta.TotalRunes
		}
	}

	hasUnfinished := r.findNextToExecute(&doc) >= 0
	canSliceMore := r.canAutoSliceMoreNovel(&doc)
	if !hasUnfinished && !canSliceMore {
		return nil, bad("当前待做篇目已全部完成；如需继续连做，请先补充新选题，或在「1. 小说导入与管理」挂载仍有未读正文的全本小说")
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
	if styles, layouts := collectXHSBatchResources(&doc, "", false); len(styles) > 0 || len(layouts) > 0 {
		pfCtx := r.parentCtx
		if pfCtx == nil {
			pfCtx = context.Background()
		}
		if lockErr := r.s.preflightLockedResources(pfCtx, styles, layouts); lockErr != nil {
			return nil, lockErr
		}
	}

	doc.RunQuotaTarget = count
	doc.RunQuotaRemaining = count
	doc.RunQuotaCompleted = 0
	doc.AutopilotStage = ""
	doc.Status = "running"
	doc.PauseReason = ""
	doc.PauseErrorCode = ""
	doc.PauseErrorExtra = nil
	doc.LastErrorCode = ""
	doc.LastErrorExtra = nil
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
			b.Items[i].ErrorCode = ""
			b.Items[i].ErrorExtra = nil
		}
	}
	if styles, layouts := collectXHSBatchResources(b, "", false); len(styles) > 0 || len(layouts) > 0 {
		pfCtx := r.parentCtx
		if pfCtx == nil {
			pfCtx = context.Background()
		}
		if lockErr := r.s.preflightLockedResources(pfCtx, styles, layouts); lockErr != nil {
			return nil, lockErr
		}
	}
	b.Status = "running"
	b.PauseReason = ""
	b.PauseErrorCode = ""
	b.PauseErrorExtra = nil
	b.LastErrorCode = ""
	b.LastErrorExtra = nil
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
		b.AutopilotStage = ""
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
	b.RunQuotaRemaining = 0
	b.AutopilotStage = ""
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
	stageLow := strings.ToLower(strings.TrimSpace(stage))
	if stageLow != "copy" {
		if styles, layouts := collectXHSBatchResources(b, topicID, stageLow == "" || stageLow == "all"); len(styles) > 0 || len(layouts) > 0 {
			pfCtx := r.parentCtx
			if pfCtx == nil {
				pfCtx = context.Background()
			}
			if lockErr := r.s.preflightLockedResources(pfCtx, styles, layouts); lockErr != nil {
				return nil, lockErr
			}
		}
	}
	it.Enabled = true
	it.Error = ""
	it.ErrorCode = ""
	it.ErrorExtra = nil
	switch stageLow {
	case "copy":
		it.CopyResult = nil
		it.Status = "copy_failed"
	case "redraw":
		// Regenerate all images using the user's edited PlanSlides without discarding slides (#304, #307).
		it.RunID = ""
		for sIdx := range it.PlanSlides {
			it.PlanSlides[sIdx].ImageID = ""
			it.PlanSlides[sIdx].ImageRunID = ""
		}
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
		b.PauseErrorCode = ""
		b.PauseErrorExtra = nil
		b.LastErrorCode = ""
		b.LastErrorExtra = nil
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

// PlanSingleTopic plans storyboard slides for one topic immediately without
// starting image generation (#307).
func (r *XHSBatchRunner) PlanSingleTopic(ctx context.Context, batchID, topicID string) (*XHSBatchDoc, error) {
	r.mu.Lock()
	if _, running := r.active[batchID]; running {
		r.mu.Unlock()
		return nil, bad("请先暂停当前批跑任务，再单独规划单篇分镜")
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		r.mu.Unlock()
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
		r.mu.Unlock()
		return nil, notFound("找不到对应选题条目")
	}
	defer r.trackSingleOpLocked(batchID)()
	b.Items[found].Enabled = true
	b.Items[found].Status = "planning"
	b.Items[found].Error = ""
	b.Items[found].Attempts++
	b.CurrentIndex = found
	_ = r.saveDocLocked(b)
	snap := *b
	r.mu.Unlock()
	r.emitBatch(&snap)

	slides, resolvedStyle, styleReason, pErr := r.planTopicSlides(ctx, &snap, found)
	if pErr != nil {
		_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, it *BatchTopicItem) {
			it.Status = "failed"
			it.Error = "分镜规划失败：" + pErr.Error()
		})
		return nil, pErr
	}
	updated, err := r.updateItem(batchID, topicID, func(doc *XHSBatchDoc, it *BatchTopicItem) {
		it.PlanSlides = slides
		it.ResolvedStyle = resolvedStyle
		it.StyleReason = styleReason
		it.Status = "plan_ready"
		it.PlanApproved = false
		it.Error = ""
		if doc.Status == "idle" {
			doc.Status = "paused_plan_review"
			doc.PauseReason = fmt.Sprintf("第 %d 篇分镜已规划完成，审校后可单张出图、本篇出图或批量出图", found+1)
		}
	})
	return updated, err
}

type PlanSingleSlideOptions struct {
	Instruction string `json:"instruction"`
	KeepLayout  bool   `json:"keepLayout"`
	KeepRole    bool   `json:"keepRole"`
}

// PlanSingleSlide re-plans ONLY one target storyboard slide (PlanSlides[slideIdx])
// with full awareness of neighboring slides (prev / current / next) and optional
// director instructions, leaving all other slides and existing images untouched (#333).
func (r *XHSBatchRunner) PlanSingleSlide(ctx context.Context, batchID, topicID string, slideIdx int, opts PlanSingleSlideOptions) (map[string]any, error) {
	r.mu.Lock()
	if _, running := r.active[batchID]; running {
		r.mu.Unlock()
		return nil, bad("请先暂停当前批跑任务，再单独重新规划分镜")
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		r.mu.Unlock()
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
		r.mu.Unlock()
		return nil, notFound("找不到对应选题条目")
	}
	if slideIdx < 0 || slideIdx >= len(b.Items[found].PlanSlides) {
		r.mu.Unlock()
		return nil, bad("分镜页码超出范围")
	}
	defer r.trackSingleOpLocked(batchID)()
	oldSlide := b.Items[found].PlanSlides[slideIdx]
	snap := *b
	snap.Items = append([]BatchTopicItem(nil), b.Items...)
	snap.Items[found].PlanSlides = append([]BatchSlidePlan(nil), b.Items[found].PlanSlides...)
	r.mu.Unlock()

	opts.Instruction = strings.TrimSpace(opts.Instruction)
	var newSlide BatchSlidePlan
	if NormalizeWorkflowKind(snap.WorkflowKind) == WorkflowKindNovelPromo {
		newSlide, err = r.planSingleNovelPromoSlide(ctx, &snap, found, slideIdx, opts)
	} else {
		newSlide, err = r.planSingleXHSSlide(ctx, &snap, found, slideIdx, opts)
	}
	if err != nil {
		return nil, err
	}

	newSlide.Index = slideIdx
	if opts.KeepRole && strings.TrimSpace(oldSlide.Role) != "" {
		newSlide.Role = strings.TrimSpace(oldSlide.Role)
	}
	if opts.KeepLayout && strings.TrimSpace(oldSlide.Layout) != "" {
		newSlide.Layout = strings.TrimSpace(oldSlide.Layout)
	}
	// Preserve existing rendered image binding so the user can review the new
	// storyboard script first or undo without losing their image (#333).
	newSlide.ImageID = oldSlide.ImageID
	newSlide.ImageRunID = oldSlide.ImageRunID

	updated, uErr := r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, it *BatchTopicItem) {
		if slideIdx >= 0 && slideIdx < len(it.PlanSlides) {
			it.PlanSlides[slideIdx] = newSlide
		}
		if it.Status == "failed" && len(it.PlanSlides) > 0 {
			it.Status = "plan_ready"
			it.Error = ""
		}
	})
	if uErr != nil {
		return nil, uErr
	}
	out := r.summaryView(updated)
	out["slide"] = newSlide
	out["topicId"] = topicID
	out["slideIndex"] = slideIdx
	return out, nil
}

// RunSingleTopic generates ONLY the chosen topic (skipping any slides that
// already have a completed image unless redraw=true) and then returns to a
// paused review state without automatically running subsequent topics (#307).
func (r *XHSBatchRunner) RunSingleTopic(batchID, topicID string, redraw bool) (*XHSBatchDoc, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, running := r.active[batchID]; running {
		return nil, bad("当前批量任务正在运行中，请先暂停后再执行单篇出图")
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
	if styles, layouts := collectXHSBatchResources(b, topicID, false); len(styles) > 0 || len(layouts) > 0 {
		pfCtx := r.parentCtx
		if pfCtx == nil {
			pfCtx = context.Background()
		}
		if lockErr := r.s.preflightLockedResources(pfCtx, styles, layouts); lockErr != nil {
			return nil, lockErr
		}
	}
	it := &b.Items[found]
	it.Enabled = true
	it.Error = ""
	it.ErrorCode = ""
	it.ErrorExtra = nil
	it.PlanApproved = true
	if redraw {
		it.RunID = ""
		for sIdx := range it.PlanSlides {
			it.PlanSlides[sIdx].ImageID = ""
			it.PlanSlides[sIdx].ImageRunID = ""
		}
		if len(it.PlanSlides) > 0 {
			it.Status = "plan_ready"
		} else {
			it.Status = "pending"
		}
	} else if it.Status == "failed" || it.Status == "skipped" || it.Status == "done" {
		if len(it.PlanSlides) > 0 {
			it.Status = "plan_ready"
		} else {
			it.Status = "pending"
		}
	}
	b.CurrentIndex = found
	b.Status = "running"
	b.PauseReason = ""
	b.PauseErrorCode = ""
	b.PauseErrorExtra = nil
	b.LastErrorCode = ""
	b.LastErrorExtra = nil
	if err := r.saveDocLocked(b); err != nil {
		return nil, err
	}

	parent := r.parentCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	r.active[batchID] = cancel
	go r.runSingleTopicLoop(ctx, batchID, found)

	copyDoc := *b
	go r.emitBatch(&copyDoc)
	return &copyDoc, nil
}

func (r *XHSBatchRunner) runSingleTopicLoop(ctx context.Context, batchID string, idx int) {
	defer func() {
		r.mu.Lock()
		delete(r.active, batchID)
		r.mu.Unlock()
	}()

	stop, _ := r.processOneTopic(ctx, batchID, idx)
	if stop || ctx.Err() != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, err := r.loadDoc(batchID)
	if err != nil || cur.Status != "running" {
		return
	}
	if r.findNextToExecute(cur) < 0 {
		cur.Status = "completed"
		cur.PauseReason = ""
	} else {
		hasPlanReady := false
		for _, item := range cur.Items {
			if item.Enabled && item.Status == "plan_ready" {
				hasPlanReady = true
				break
			}
		}
		if hasPlanReady || cur.GateMode == GatePlanFirst || cur.GateMode == GatePlanEach {
			cur.Status = "paused_plan_review"
		} else {
			cur.Status = "paused"
		}
		cur.PauseReason = fmt.Sprintf("第 %d 篇已完成出图与配文，可继续审校其他篇目或点击「批量出图」跑完剩余", idx+1)
	}
	_ = r.saveDocLocked(cur)
	r.emitBatch(cur)
}

// GenerateSingleSlide generates (or regenerates) one individual storyboard slide
// using the same field-assembled prompt pipeline as the Create tab (#307).
func (r *XHSBatchRunner) GenerateSingleSlide(ctx context.Context, batchID, topicID string, slideIdx int) (map[string]any, error) {
	r.mu.Lock()
	if _, running := r.active[batchID]; running {
		r.mu.Unlock()
		return nil, bad("批量任务正在运行中，请先暂停后再执行单张出图")
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		r.mu.Unlock()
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
		r.mu.Unlock()
		return nil, notFound("找不到对应选题条目")
	}
	it := b.Items[found]
	if slideIdx < 0 || slideIdx >= len(it.PlanSlides) {
		r.mu.Unlock()
		return nil, bad("分镜页码超出范围")
	}
	if strings.TrimSpace(effectiveSlideThemeForWorkflow(it.PlanSlides[slideIdx], slideIdx, b.WorkflowKind)) == "" {
		r.mu.Unlock()
		return nil, bad("请先填写该页主题后再出图")
	}
	defer r.trackSingleOpLocked(batchID)()
	snap := *b
	r.mu.Unlock()

	// Ensure a valid style is resolved for this topic before generating.
	resolvedStyle := strings.TrimSpace(it.ResolvedStyle)
	resolvedReason := it.StyleReason
	if resolvedStyle == "" || !r.isResolvedStyleValidForBatch(ctx, &snap, found) {
		fixedStyle, reason, aiCands := r.resolveDeterministicStyle(ctx, &snap, found)
		if fixedStyle != "" {
			resolvedStyle = fixedStyle
			resolvedReason = reason
		} else if len(aiCands) > 0 {
			resolvedStyle = aiCands[r.enabledOrdinal(&snap, found)%len(aiCands)].Number
			resolvedReason = firstStr(reason, "候选画风")
		} else {
			resolvedStyle = firstStr(snap.VisualConfig.Style1, snap.Persona.DefaultStyle, "FA-002")
		}
		it.ResolvedStyle = resolvedStyle
		it.StyleReason = resolvedReason
	}

	coverAnchorPath := ""
	if slideIdx > 0 && snap.EffectiveCoverVisualAnchor() && modelSupportsRefImages(snap.VisualConfig.ModelRef) {
		resolved := r.resolveTopicSlideImages(it)
		if len(resolved) > 0 && resolved[0] != nil && resolved[0].Status == "done" && resolved[0].Path != "" {
			coverAnchorPath = resolved[0].Path
		}
	}
	item := buildSlideGenerateItem(&snap, it, slideIdx, coverAnchorPath)
	topicSub := sanitizeName(firstNRunes(firstStr(it.Topic, fmt.Sprintf("笔记%02d", it.Index+1)), 22))
	if topicSub == "" {
		topicSub = fmt.Sprintf("笔记%02d", it.Index+1)
	}
	req := generateRequest{
		Mode:            "canvas",
		Title:           firstNRunes(fmt.Sprintf("%s · P%d", it.Topic, slideIdx+1), 36),
		OriginalRequest: effectiveSlideThemeForWorkflow(it.PlanSlides[slideIdx], slideIdx, snap.WorkflowKind),
		ModelRef:        snap.VisualConfig.ModelRef,
		Resolution:      firstStr(snap.VisualConfig.Resolution, "1k"),
		Quality:         snap.VisualConfig.Quality,
		Confirmed:       true,
		GroupID:         snap.ID,
		GroupTitle:      firstStr(snap.Title, snap.Persona.Name, "小红书批量笔记"),
		OutputRelDir:    batchOutputRelDir(&snap),
		OutputSubDir:    fmt.Sprintf("%02d_%s", it.Index+1, topicSub),
		SubRun:          len(it.PlanSlides) > 1 || strings.TrimSpace(it.RunID) != "",
		SeriesOutline:   slideSeriesContext(&snap, it, slideIdx),
		Items:           []generateItem{item},
	}

	res, err := r.s.executeGenerate(ctx, req)
	if err != nil {
		return nil, err
	}
	var runObj *store.Run
	if ro, ok := res["run"].(*store.Run); ok && ro != nil {
		runObj = ro
	}
	if runObj == nil || runObj.ID == "" {
		return nil, bad("提交单张出图未返回 runId")
	}
	imgs, _ := r.s.DB.Images(runObj.ID)
	var createdImg store.Image
	if len(imgs) > 0 {
		createdImg = imgs[0]
		runObj.Images = imgs
	}

	updated, err := r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, target *BatchTopicItem) {
		target.ResolvedStyle = resolvedStyle
		if resolvedReason != "" {
			target.StyleReason = resolvedReason
		}
		if slideIdx >= 0 && slideIdx < len(target.PlanSlides) {
			target.PlanSlides[slideIdx].ImageID = createdImg.ID
			target.PlanSlides[slideIdx].ImageRunID = runObj.ID
		}
		if target.RunID == "" {
			target.RunID = runObj.ID
		}
	})
	if err != nil {
		return nil, err
	}

	// Watch the single image asynchronously so the batch UI and any existing post
	// draft refresh automatically once generation completes.
	if createdImg.ID != "" {
		go r.watchSingleSlideImage(batchID, topicID, createdImg.ID)
	}

	out := r.summaryView(updated)
	out["run"] = runObj
	out["image"] = createdImg
	out["topicId"] = topicID
	out["slideIndex"] = slideIdx
	return out, nil
}

func (r *XHSBatchRunner) watchSingleSlideImage(batchID, topicID, imageID string) {
	parent := r.parentCtx
	if parent == nil {
		parent = context.Background()
	}
	interval := r.pollInterval
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	deadline := time.Now().Add(15 * time.Minute)
	for {
		if time.Now().After(deadline) {
			return
		}
		im, err := r.s.DB.GetImage(imageID)
		if err != nil {
			return
		}
		if im.Status != "queued" && im.Status != "running" {
			r.mu.Lock()
			b, lErr := r.loadDoc(batchID)
			if lErr == nil {
				for i := range b.Items {
					if b.Items[i].ID == topicID {
						if im.Status == "done" && b.Items[i].PostID != "" {
							_, _, _ = r.assembleTopicPost(b, b.Items[i])
						}
						break
					}
				}
				copyDoc := *b
				r.mu.Unlock()
				r.emitBatch(&copyDoc)
				return
			}
			r.mu.Unlock()
			return
		}
		select {
		case <-parent.Done():
			return
		case <-ticker.C:
		}
	}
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

		quotaMode := b.RunQuotaRemaining > 0

		// Gate 2 (plan_first): before plan approval, plan ALL enabled pending topics first (bypassed during quota-bounded autopilot).
		if !quotaMode && b.GateMode == GatePlanFirst && !b.PlanApproved {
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
			if quotaMode && r.canAutoSliceMoreNovel(b) {
				added, exhausted, sliceErr := r.appendNextNovelBookSlice(ctx, batchID)
				if ctx.Err() != nil {
					return
				}
				if sliceErr != nil {
					r.tripCircuitBreakerErr(batchID, "", "自动往后切段拆解小说失败："+sliceErr.Error(), "", sliceErr)
					return
				}
				if added > 0 {
					continue
				}
				if exhausted {
					r.mu.Lock()
					if cur, err := r.loadDoc(batchID); err == nil && cur.Status == "running" {
						cur.Status = "completed"
						cur.AutopilotStage = ""
						if cur.NovelAutopilot != nil && cur.NovelAutopilot.UseSegmentQueue && len(cur.NovelAutopilot.CompletedSegments) > 0 {
							cur.PauseReason = fmt.Sprintf("✅ AI 全自动托管已完成所选 %d 章（共 %d 集漫剧与成片），可打开「🎬 剧集与成片检阅台」集中检阅！", len(cur.NovelAutopilot.CompletedSegments), len(cur.Items))
						} else if cur.RunQuotaCompleted > 0 {
							cur.PauseReason = fmt.Sprintf("✅ 全书正文已拆解并制作完毕（本轮共连做 %d 篇）", cur.RunQuotaCompleted)
						} else {
							cur.PauseReason = ""
						}
						cur.RunQuotaRemaining = 0
						_ = r.saveDocLocked(cur)
						r.emitBatch(cur)
					}
					r.mu.Unlock()
					return
				}
			}
			r.mu.Lock()
			if cur, err := r.loadDoc(batchID); err == nil && cur.Status == "running" {
				cur.Status = "completed"
				cur.RunQuotaRemaining = 0
				cur.AutopilotStage = ""
				cur.PauseReason = ""
				_ = r.saveDocLocked(cur)
				r.emitBatch(cur)
			}
			r.mu.Unlock()
			return
		}

		// Gate 2 (plan_each): plan one topic's storyboard + on-image copy, then pause for review before drawing (#304).
		if !quotaMode && b.GateMode == GatePlanEach && !b.Items[nextIdx].PlanApproved {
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

		if completedTopic {
			r.mu.Lock()
			cur, err := r.loadDoc(batchID)
			if err == nil && cur.Status == "running" {
				if cur.RunQuotaRemaining > 0 {
					cur.RunQuotaCompleted++
					cur.RunQuotaRemaining--
					cur.AutopilotStage = ""
					if cur.RunQuotaRemaining == 0 {
						hasMoreItems := r.findNextToExecute(cur) >= 0
						hasMoreBook := r.canAutoSliceMoreNovel(cur)
						if hasMoreItems || hasMoreBook {
							target := cur.RunQuotaTarget
							if target <= 0 {
								target = cur.RunQuotaCompleted
							}
							cur.Status = "paused"
							cur.PauseReason = fmt.Sprintf("✅ 定额巡航已完成 %d 篇！请抽检成片效果，满意可继续点击「🚀 连做 %d 篇」或进入审片台微调", cur.RunQuotaCompleted, target)
							_ = r.saveDocLocked(cur)
							r.emitBatch(cur)
							r.mu.Unlock()
							return
						}
					}
					_ = r.saveDocLocked(cur)
					r.emitBatch(cur)
					r.mu.Unlock()
					continue
				}

				// Gate 2 (canary): after the first topic completes, pause for visual/copy inspection.
				if cur.GateMode == GateCanary && !cur.CanaryApproved {
					if r.findNextToExecute(cur) >= 0 {
						cur.Status = "paused_canary"
						cur.PauseReason = "首篇试跑已完成，请预览画风与文案效果；满意后点击「继续执行」自动跑完剩余选题"
						_ = r.saveDocLocked(cur)
						r.emitBatch(cur)
						r.mu.Unlock()
						return
					}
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
	r.tripCircuitBreakerErr(batchID, topicID, errMsg, itemStatus, nil)
}

func (r *XHSBatchRunner) tripCircuitBreakerErr(batchID, topicID, errMsg string, itemStatus string, cause error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.loadDoc(batchID)
	if err != nil {
		return
	}
	errCode, errExtra := extractStructuredError(cause, r.s.siteBaseURL())
	for i := range b.Items {
		if b.Items[i].ID == topicID {
			if itemStatus != "" {
				b.Items[i].Status = itemStatus
			}
			b.Items[i].Error = errMsg
			b.Items[i].ErrorCode = errCode
			b.Items[i].ErrorExtra = cloneExtraMap(errExtra)
			break
		}
	}
	b.Status = "paused_error"
	b.AutopilotStage = ""
	b.PauseReason = errMsg
	b.PauseErrorCode = errCode
	b.PauseErrorExtra = cloneExtraMap(errExtra)
	b.LastErrorCode = errCode
	b.LastErrorExtra = cloneExtraMap(errExtra)
	_ = r.saveDocLocked(b)
	r.emitBatch(b)
}

func (r *XHSBatchRunner) canAutoSliceMoreNovel(b *XHSBatchDoc) bool {
	if b == nil || NormalizeWorkflowKind(b.WorkflowKind) != WorkflowKindNovelPromo || b.NovelAutopilot == nil {
		return false
	}
	ap := b.NovelAutopilot
	if !ap.Enabled || strings.TrimSpace(ap.BookID) == "" || ap.BookExhausted {
		return false
	}
	if ap.UseSegmentQueue {
		return len(ap.SegmentQueue) > 0
	}
	return true
}

func buildBatchPreviousContext(items []BatchTopicItem) string {
	var recent []BatchTopicItem
	for i := len(items) - 1; i >= 0 && len(recent) < 2; i-- {
		if !items[i].Enabled || strings.TrimSpace(items[i].Topic) == "" {
			continue
		}
		recent = append([]BatchTopicItem{items[i]}, recent...)
	}
	if len(recent) == 0 {
		return ""
	}
	var parts []string
	for _, ep := range recent {
		var segs []string
		segs = append(segs, "《"+strings.TrimSpace(ep.Topic)+"》")
		if p := strings.TrimSpace(ep.Payoff); p != "" {
			segs = append(segs, "阶段结果："+p)
		} else if ex := strings.TrimSpace(ep.SourceExcerpt); ex != "" {
			segs = append(segs, "梗概："+firstNRunes(ex, 120))
		}
		if c := strings.TrimSpace(ep.Cliffhanger); c != "" {
			segs = append(segs, "结尾悬念："+c)
		}
		parts = append(parts, strings.Join(segs, "；"))
	}
	return strings.Join(parts, "\n")
}

func isAutoRefEligibleCoreCharacter(ch NovelCharacter) bool {
	if len(ch.RefSpecs) > 0 {
		return false
	}
	if strings.TrimSpace(ch.Name) == "" || strings.TrimSpace(firstStr(ch.Appearance, ch.BaseFeatures)) == "" {
		return false
	}
	scope := strings.ToLower(strings.TrimSpace(ch.Scope))
	if scope == "ephemeral" {
		return false
	}
	if scope == "core" {
		return true
	}
	rt := strings.TrimSpace(ch.RoleTag)
	for _, kw := range []string{"主角", "男主", "女主", "主人公", "核心", "大反派", "宿敌"} {
		if strings.Contains(rt, kw) && !isRelativeRoleTag(rt) {
			return true
		}
	}
	return false
}

func (r *XHSBatchRunner) setAutopilotStage(batchID, stage string) {
	r.mu.Lock()
	b, err := r.loadDoc(batchID)
	if err != nil || b.Status != "running" {
		r.mu.Unlock()
		return
	}
	b.AutopilotStage = stage
	_ = r.saveDocLocked(b)
	snap := *b
	r.mu.Unlock()
	r.emitBatch(&snap)
}

func (r *XHSBatchRunner) syncNovelAutopilotBackToCanvasDoc(b *XHSBatchDoc, slicedText string) {
	if r.s == nil || r.s.DB == nil || b == nil || strings.TrimSpace(b.CanvasID) == "" {
		return
	}
	doc, err := r.s.DB.GetDoc("canvas", b.CanvasID)
	if err != nil || doc.Deleted {
		return
	}
	var rawMap map[string]any
	if json.Unmarshal(doc.Data, &rawMap) != nil || rawMap == nil {
		return
	}
	nodesRaw, ok := rawMap["nodes"].([]any)
	if !ok || len(nodesRaw) == 0 {
		return
	}
	ap := b.NovelAutopilot
	var episodesJSON []any
	if rawEp, mErr := json.Marshal(b.Items); mErr == nil {
		_ = json.Unmarshal(rawEp, &episodesJSON)
	}
	var charsJSON, propsJSON, scenesJSON []any
	if b.NovelBible != nil {
		if buf, e := json.Marshal(b.NovelBible.Characters); e == nil {
			_ = json.Unmarshal(buf, &charsJSON)
		}
		if buf, e := json.Marshal(b.NovelBible.Props); e == nil {
			_ = json.Unmarshal(buf, &propsJSON)
		}
		if buf, e := json.Marshal(b.NovelBible.Scenes); e == nil {
			_ = json.Unmarshal(buf, &scenesJSON)
		}
	}

	changed := false
	for _, nRaw := range nodesRaw {
		nm, ok := nRaw.(map[string]any)
		if !ok {
			continue
		}
		ntype, _ := nm["type"].(string)
		switch ntype {
		case "novel_book":
			if ap != nil && ap.LastSliceEndRune > 0 {
				nm["sliceStartRune"] = ap.LastSliceStartRune
				nm["sliceEndRune"] = ap.LastSliceEndRune
				nm["sliceLabel"] = ap.LastSliceLabel
				changed = true
			}
		case "novel_source":
			if ap != nil && ap.LastSliceEndRune > 0 {
				nm["sliceStartRune"] = ap.LastSliceStartRune
				nm["sliceEndRune"] = ap.LastSliceEndRune
				nm["sliceLabel"] = ap.LastSliceLabel
				if strings.TrimSpace(slicedText) != "" {
					nm["novelText"] = slicedText
				}
			}
			if len(episodesJSON) > 0 {
				nm["episodes"] = episodesJSON
			}
			changed = true
		case "novel_bible":
			if b.NovelBible != nil {
				if b.NovelBible.EraSpec != "" {
					nm["eraSpec"] = b.NovelBible.EraSpec
				}
				if b.NovelBible.WorldSummary != "" {
					nm["worldSummary"] = b.NovelBible.WorldSummary
				}
				if charsJSON != nil {
					nm["characters"] = charsJSON
				}
				if propsJSON != nil {
					nm["props"] = propsJSON
				}
				if scenesJSON != nil {
					nm["scenes"] = scenesJSON
				}
				changed = true
			}
		case "novel_director":
			if b.NodeID == "" || nm["id"] == b.NodeID {
				nm["batchId"] = b.ID
				changed = true
			}
		}
	}
	if !changed {
		return
	}
	if updatedBytes, mErr := json.Marshal(rawMap); mErr == nil {
		doc.Data = updatedBytes
		doc.Dirty = true
		_ = r.s.DB.PutDoc(&doc)
	}
}

// appendNextNovelBookSlice slices the next window from the attached NovelBook,
// runs incremental story/bible analysis with previousContext continuity, optionally
// generates anchor sheets for newly introduced core characters, and appends new
// episodes directly into the active batch (#336).
func (r *XHSBatchRunner) appendNextNovelBookSlice(ctx context.Context, batchID string) (added int, exhausted bool, err error) {
	r.mu.Lock()
	b, lErr := r.loadDoc(batchID)
	if lErr != nil {
		r.mu.Unlock()
		return 0, false, lErr
	}
	if b.Status != "running" || !r.canAutoSliceMoreNovel(b) {
		r.mu.Unlock()
		return 0, true, nil
	}
	ap := *b.NovelAutopilot
	var snapBible *NovelBible
	if b.NovelBible != nil {
		bCopy := *b.NovelBible
		snapBible = NormalizeNovelBible(&bCopy)
	}
	snapItems := append([]BatchTopicItem(nil), b.Items...)
	snapVisual := b.VisualConfig
	snapCopyModel := b.CopyConfig.ModelRef
	snapOnError := b.OnError
	snapTitle := b.Title
	r.mu.Unlock()

	meta, err := loadNovelBookMeta(ap.BookID)
	if err != nil {
		return 0, false, err
	}
	if ap.UseSegmentQueue {
		if len(ap.SegmentQueue) == 0 {
			r.mu.Lock()
			if cur, e := r.loadDoc(batchID); e == nil && cur.NovelAutopilot != nil {
				cur.NovelAutopilot.BookExhausted = true
				cur.AutopilotStage = ""
				_ = r.saveDocLocked(cur)
				r.emitBatch(cur)
			}
			r.mu.Unlock()
			return 0, true, nil
		}
	} else if ap.NextStartRune >= meta.TotalRunes {
		r.mu.Lock()
		if cur, e := r.loadDoc(batchID); e == nil && cur.NovelAutopilot != nil {
			cur.NovelAutopilot.BookExhausted = true
			cur.AutopilotStage = ""
			_ = r.saveDocLocked(cur)
			r.emitBatch(cur)
		}
		r.mu.Unlock()
		return 0, true, nil
	}
	content, err := loadNovelBookContent(ap.BookID)
	if err != nil {
		return 0, false, err
	}
	winRunes := ap.WindowRunes
	if winRunes < 1500 {
		winRunes = novelDefaultWindowRunes
	}
	var sliced map[string]any
	poppedSegIdx := -1
	if ap.UseSegmentQueue && len(ap.SegmentQueue) > 0 {
		poppedSegIdx = ap.SegmentQueue[0]
		sliced = sliceNovelBySegments(meta, content, poppedSegIdx, poppedSegIdx)
	} else {
		sliced = sliceNovelByRuneWindow(meta, content, ap.NextStartRune, winRunes)
	}
	sliceText := strings.TrimSpace(asString(sliced["text"]))
	startRune, _ := sliced["startRune"].(int)
	endRune, _ := sliced["endRune"].(int)
	hasMore, _ := sliced["hasMore"].(bool)
	sliceLabel := strings.TrimSpace(asString(sliced["label"]))
	if ap.UseSegmentQueue {
		hasMore = len(ap.SegmentQueue) > 1
	} else if endRune <= ap.NextStartRune {
		endRune = minInt(meta.TotalRunes, ap.NextStartRune+winRunes)
		hasMore = endRune < meta.TotalRunes
	}
	if utf8.RuneCountInString(sliceText) < 30 {
		r.mu.Lock()
		if cur, e := r.loadDoc(batchID); e == nil && cur.NovelAutopilot != nil {
			if ap.UseSegmentQueue && len(cur.NovelAutopilot.SegmentQueue) > 0 {
				cur.NovelAutopilot.SegmentQueue = cur.NovelAutopilot.SegmentQueue[1:]
				cur.NovelAutopilot.BookExhausted = len(cur.NovelAutopilot.SegmentQueue) == 0
			} else {
				cur.NovelAutopilot.NextStartRune = meta.TotalRunes
				cur.NovelAutopilot.BookExhausted = true
			}
			cur.AutopilotStage = ""
			_ = r.saveDocLocked(cur)
			r.emitBatch(cur)
		}
		r.mu.Unlock()
		if ap.UseSegmentQueue {
			return 0, !hasMore, nil
		}
		return 0, true, nil
	}

	r.setAutopilotStage(batchID, fmt.Sprintf("📚 正在自动切取下一段原文（%s）并拆解分集…", firstStr(sliceLabel, meta.Title)))

	eraSpec := ""
	bookTitle := firstStr(meta.Title, snapTitle)
	if snapBible != nil {
		if snapBible.EraSpec != "" {
			eraSpec = snapBible.EraSpec
		}
		if snapBible.Title != "" {
			bookTitle = snapBible.Title
		}
	}

	anRes, err := r.s.executeNovelAnalyze(ctx, novelAnalyzeParams{
		ProjectID:         ap.ProjectID,
		EraSpec:           eraSpec,
		Title:             bookTitle,
		Text:              sliceText,
		ExistingBible:     snapBible,
		IncrementalBible:  true,
		SplitMode:         ap.SplitMode,
		EpisodeCount:      ap.EpisodeCount,
		EpisodeCountAuto:  ap.EpisodeCountAuto,
		DefaultImageCount: ap.DefaultImageCount,
		ImageCountAuto:    ap.ImageCountAuto,
		NarrativePOV:      ap.NarrativePOV,
		AdaptStyle:        ap.AdaptStyle,
		PreviousContext:   buildBatchPreviousContext(snapItems),
		Direction:         ap.Direction,
		ModelRef:          firstStr(ap.AnalyzeModelRef, snapCopyModel),
	})
	if err != nil {
		return 0, false, err
	}
	if ctx.Err() != nil {
		return 0, false, ctx.Err()
	}

	var analyzedBible *NovelBible
	if nb, ok := anRes["bible"].(*NovelBible); ok && nb != nil {
		analyzedBible = nb
	}
	// Preserve all existing locked character/prop/scene assets across earlier episodes in this batch
	// while merging newly discovered assets from the current slice.
	mergedBible := mergeIncrementalNovelBible(snapBible, analyzedBible)
	if mergedBible != nil && snapVisual.Style1 != "" && mergedBible.Style == "" {
		mergedBible.Style = snapVisual.Style1
	}

	// Generate anchor reference sheets in parallel for all unlocked on-stage characters, props & scenes (#368).
	if ap.AutoCoreCharacterRefs && mergedBible != nil {
		generatedSheets, sErr := r.s.ensureBibleMissingAssetsLockedParallel(
			ctx,
			mergedBible,
			firstStr(ap.AssetImageModelRef, snapVisual.ModelRef),
			firstStr(ap.AssetResolution, "1k"),
			3,
			true, // legacy quota auto-slice skips ephemeral background extras
			func(done, total int, label string, _ *NovelBible) {
				r.setAutopilotStage(batchID, fmt.Sprintf("🎨 圣经定妆：%s", label))
			},
		)
		if sErr != nil && (isCircuitBreakerError(sErr) || snapOnError == OnErrorPause) {
			return 0, false, fmt.Errorf("圣经缺失定妆图自动补齐失败：%w", sErr)
		}
		if generatedSheets > 0 && strings.TrimSpace(ap.ProjectID) != "" {
			if proj, pErr := r.s.loadNovelProject(ap.ProjectID); pErr == nil && proj != nil {
				if mv := mergeBibleIntoNovelVault(&proj.Vault, mergedBible); mv != nil {
					proj.Vault = *mv
					_, _ = r.s.saveNovelProjectDoc(proj)
				}
			}
		}
	}

	if ap.AutoDesignVoices && mergedBible != nil {
		r.setAutopilotStage(batchID, "🎙️ 正在为本章新登场角色自动匹配专属声线（保留既有角色配音）…")
		if ensureNovelBibleVoicesConfigured(mergedBible) && strings.TrimSpace(ap.ProjectID) != "" && r.s != nil {
			if proj, pErr := r.s.loadNovelProject(ap.ProjectID); pErr == nil && proj != nil {
				if mv := mergeBibleIntoNovelVault(&proj.Vault, mergedBible); mv != nil {
					proj.Vault = *mv
					_, _ = r.s.saveNovelProjectDoc(proj)
				}
			}
		}
	}

	newEpisodes, _ := anRes["episodes"].([]BatchTopicItem)
	if len(newEpisodes) == 0 {
		r.mu.Lock()
		if cur, e := r.loadDoc(batchID); e == nil && cur.NovelAutopilot != nil {
			if ap.UseSegmentQueue && len(cur.NovelAutopilot.SegmentQueue) > 0 {
				cur.NovelAutopilot.SegmentQueue = cur.NovelAutopilot.SegmentQueue[1:]
				if poppedSegIdx >= 0 {
					cur.NovelAutopilot.CompletedSegments = append(cur.NovelAutopilot.CompletedSegments, poppedSegIdx)
				}
				cur.NovelAutopilot.BookExhausted = len(cur.NovelAutopilot.SegmentQueue) == 0
			} else {
				cur.NovelAutopilot.NextStartRune = endRune
				cur.NovelAutopilot.BookExhausted = !hasMore
			}
			cur.AutopilotStage = ""
			_ = r.saveDocLocked(cur)
			r.emitBatch(cur)
		}
		r.mu.Unlock()
		return 0, !hasMore, nil
	}

	r.mu.Lock()
	cur, lErr := r.loadDoc(batchID)
	if lErr != nil {
		r.mu.Unlock()
		return 0, false, lErr
	}
	baseLen := len(cur.Items)
	shortChapterLabel := strings.TrimSpace(strings.Split(sliceLabel, "（")[0])
	if shortChapterLabel == "" {
		shortChapterLabel = sliceLabel
	}
	for i := range newEpisodes {
		ep := newEpisodes[i]
		if strings.TrimSpace(ep.ID) == "" {
			ep.ID = "tp_" + newShortID()
		}
		ep.Index = baseLen + i
		ep.SourceLabel = firstStr(shortChapterLabel, sliceLabel)
		ep.AutoAppended = true
		ep.Enabled = true
		ep.Status = "pending"
		cur.Items = append(cur.Items, ep)
	}
	if mergedBible != nil {
		cur.NovelBible = NormalizeNovelBible(mergedBible)
	}
	if cur.NovelAutopilot != nil {
		cur.NovelAutopilot.LastSliceStartRune = startRune
		cur.NovelAutopilot.LastSliceEndRune = endRune
		cur.NovelAutopilot.LastSliceLabel = sliceLabel
		cur.NovelAutopilot.NextStartRune = endRune
		if ap.UseSegmentQueue && len(cur.NovelAutopilot.SegmentQueue) > 0 {
			cur.NovelAutopilot.SegmentQueue = cur.NovelAutopilot.SegmentQueue[1:]
			if poppedSegIdx >= 0 {
				cur.NovelAutopilot.CompletedSegments = append(cur.NovelAutopilot.CompletedSegments, poppedSegIdx)
			}
			cur.NovelAutopilot.BookExhausted = len(cur.NovelAutopilot.SegmentQueue) == 0
		} else {
			cur.NovelAutopilot.BookExhausted = !hasMore
		}
	}
	cur.AutopilotStage = ""
	if sErr := r.saveDocLocked(cur); sErr != nil {
		r.mu.Unlock()
		return 0, false, sErr
	}
	savedCopy := *cur
	r.mu.Unlock()

	if r.s != nil && strings.TrimSpace(ap.ProjectID) != "" {
		r.s.recordAutopilotChapterInProject(ap.ProjectID, savedCopy.CanvasID, savedCopy.ID, poppedSegIdx, shortChapterLabel, sliceLabel, startRune, endRune, len(newEpisodes), "analyzed")
	}

	r.syncNovelAutopilotBackToCanvasDoc(&savedCopy, sliceText)
	r.emitBatch(&savedCopy)
	return len(newEpisodes), !hasMore, nil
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
		if ae.Status == http.StatusPaymentRequired || ae.Status == http.StatusUnauthorized ||
			ae.Code == "insufficient_cash" || ae.Code == "insufficient_credits" ||
			ae.Code == "asset_locked" || ae.Code == "resource_locked" || ae.Code == "site_model_required" {
			return true
		}
	}
	var se *site.APIError
	if errors.As(err, &se) {
		if se.Status == http.StatusPaymentRequired || se.Status == http.StatusUnauthorized ||
			se.Code == "insufficient_cash" || se.Code == "insufficient_credits" ||
			se.Code == "asset_locked" || se.Code == "resource_locked" {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	for _, kw := range []string{"余额不足", "积分不足", "尚未解锁", "insufficient", "not logged in", "未登录", "登录已过期", "付费", "asset_locked", "resource_locked", "site_model_required", "已隐藏提示词", "402", "401"} {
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
			r.tripCircuitBreakerErr(batchID, topicID, "分镜规划失败："+err.Error(), "failed", err)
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
				r.tripCircuitBreakerErr(batchID, topicID, fmt.Sprintf("第 %d 篇分镜规划失败：%s", idx+1, err.Error()), "failed", err)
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

		runID, imgDone, imgFailed, imgErr, cbTrip, imgCause := r.runTopicImages(ctx, b, idx)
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
			r.tripCircuitBreakerErr(batchID, topicID, fmt.Sprintf("第 %d 篇出图中断：%s", idx+1, imgErr), itemSt, imgCause)
			return true, false
		}
		if imgDone == 0 {
			errMsg := firstStr(imgErr, "本篇全部配图生成失败")
			if b.OnError == OnErrorPause {
				r.tripCircuitBreakerErr(batchID, topicID, fmt.Sprintf("第 %d 篇出图失败：%s", idx+1, errMsg), "failed", imgCause)
				return true, false
			}
			errCode, errExtra := extractStructuredError(imgCause, r.s.siteBaseURL())
			_, _ = r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
				item.Status = "failed"
				item.Error = errMsg
				item.ErrorCode = errCode
				item.ErrorExtra = errExtra
			})
			return false, false
		}
		if imgFailed > 0 && b.OnError == OnErrorPause {
			r.tripCircuitBreakerErr(batchID, topicID, fmt.Sprintf("第 %d 篇有 %d 张配图失败（已完成 %d 张）：%s", idx+1, imgFailed, imgDone, imgErr), "partial", imgCause)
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
				r.tripCircuitBreakerErr(batchID, topicID, fmt.Sprintf("第 %d 篇文案生成失败：%s", idx+1, err.Error()), "copy_failed", err)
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
	if finalStatus == "done" && b.AutoRenderVideo && r.s != nil {
		r.s.autoSynthesizeEpisodeVideo(ctx, batchID, topicID)
	}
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
	bibleStyle := ""
	if NormalizeWorkflowKind(b.WorkflowKind) == WorkflowKindNovelPromo && b.NovelBible != nil {
		bibleStyle = strings.TrimSpace(b.NovelBible.Style)
	}
	fallbackStyle := firstStr(bibleStyle, b.VisualConfig.Style1, b.Persona.DefaultStyle)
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
	if NormalizeWorkflowKind(b.WorkflowKind) == WorkflowKindNovelPromo {
		return r.planNovelPromoSlides(ctx, b, idx)
	}
	it := b.Items[idx]
	count := clampBatchImageCount(it.ImageCount, b.Persona.DefaultImageCount)
	fixedStyle, styleReason, aiCands := r.resolveDeterministicStyle(ctx, b, idx)
	ipSpecs, _ := splitBatchRefs(b)
	hasIPRefs := len(ipSpecs) > 0
	ipMode := NormalizeIPRefMode(firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode))
	useIPPlanning := hasIPRefs && ipMode != IPRefModeNone

	isComicBatch := isComicOrStoryText(b.Persona.Niche + " " + it.Topic)
	var sys strings.Builder
	sys.WriteString("你是资深小红书图文内容策划主编。请根据博主身份、单篇选题和目标图片张数，规划一套结构清晰的多页内容分镜。\n")
	sys.WriteString("硬性要求：\n")
	if isComicBatch {
		sys.WriteString(fmt.Sprintf("1. 必须严格规划 %d 页漫画/故事分镜：**严禁在第 1 页做封面主题图或大标题海报页！**第 1 页（role=cover）直接进入故事第 1 幕真实剧情画面与动作，中间页（role=body）顺叙推进剧情，最后一页（张数>=3时，role=summary）自然收束或留悬念。\n", count))
	} else {
		sys.WriteString(fmt.Sprintf("1. 必须严格规划 %d 页分镜：第 1 页为小红书封面图（role=cover），中间页为核心干货/步骤/对比（role=body），最后一页（张数>=3时）为总结清单或互动引导（role=summary）。\n", count))
	}
	sys.WriteString("2. 视觉构图、笔触、色调、光影与版式交由生图模型结合画风和图型自行发挥，请勿编写镜头角度或留白排版指令（如特写、镜头视角、画面留白放标题等），也不要拆分为两个字段。**单张自包含铁律**：生图模型每次只看当前这一页，没有任何上下文！每页只输出：title（简短页签，<=10字）和 theme（统一在单一字段内按「主题：……\\n文案：……」格式写出：主题部分 40~90 字，必须写齐具体人物身份/角色名（严禁裸代词「她/他/两人/主角/对方」）、具体时间地点、可被画出来的动作神态与关键物件，不用写「开头吸引画面：」「封面：」等角色标签；文案部分给出呈现在该图上的精炼小红书文案/金句/要点）。\n")
	if isComicBatch {
		sys.WriteString("3. 特别注意：第 1 页直接开始讲故事，不要画封面标题图；后续内容页与结尾页紧扣角色与本篇故事顺叙推进，不要在 theme 中写「封面」「小红书第X张卡片」「总主题」等元标注（系统会在生图时自动作为不显示在图上的隐藏背景附带给生图模型）。\n")
	} else {
		sys.WriteString("3. 特别注意：第 1 页（role=cover）是小红书封面图，请在 theme 中直接给出有点击欲的封面主题/主标题（可注明这是小红书封面图）；后续内容页与结尾页紧扣博主身份与本篇选题、语义自洽具体，不要在 theme 中写「小红书第X张卡片」「总主题」等元标注（系统会在生图时自动作为不显示在图上的隐藏背景附带给生图模型）。\n")
	}
	nextRule := 4
	if useIPPlanning {
		switch ipMode {
		case IPRefModeAll:
			sys.WriteString(fmt.Sprintf("%d. 本博主配有固定 IP 形象参考图且策略为「每页出镜」：请为每页设置 useRef=true 与 refReason（12字内理由）。\n", nextRule))
		case IPRefModeCoverSummary:
			sys.WriteString(fmt.Sprintf("%d. 本博主配有固定 IP 形象参考图且策略为「仅封面与结尾出镜」：封面（cover）与结尾（summary）页请设 useRef=true，其余中间干货页设 useRef=false，每页附 12 字内 refReason。\n", nextRule))
		default: // auto
			sys.WriteString(fmt.Sprintf("%d. 本博主配有固定 IP 形象参考图，请你按每页内容智能决定是否传入 IP 参考图（输出 useRef: true/false 与 12 字内 refReason）：封面、体验/情绪/场景互动与结尾引导页优先设 useRef=true；纯数据对比、清单罗列、步骤要点或物件说明页请设 useRef=false。\n", nextRule))
		}
		nextRule++
	}
	if len(aiCands) > 0 {
		sys.WriteString(fmt.Sprintf("%d. 你必须从下方「可选画风候选列表」中为本篇挑选 1 个最贴合的 style 编号（整篇所有页共用这 1 个画风），并用 15 字内写出 styleReason。\n", nextRule))
	}
	sys.WriteString("严格只输出一个 JSON 对象，不要包含 Markdown 代码块或任何额外解释：\n")
	if useIPPlanning {
		sys.WriteString(`{"style":"画风编号(如有候选)","styleReason":"选择理由","slides":[{"role":"cover","title":"封面","theme":"主题：本页要讲述的核心故事或叙事内容\n文案：呈现在这张图上的精炼标题或金句","useRef":true,"refReason":"封面IP出镜吸睛"}]}`)
	} else {
		sys.WriteString(`{"style":"画风编号(如有候选)","styleReason":"选择理由","slides":[{"role":"cover","title":"封面","theme":"主题：本页要讲述的核心故事或叙事内容\n文案：呈现在这张图上的精炼标题或金句"}]}`)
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

	if stratBlock := buildStoryboardStrategyPromptBlock(b.StoryboardStrategy); stratBlock != "" {
		user.WriteString(stratBlock)
	}
	modelRef := strings.TrimSpace(b.CopyConfig.ModelRef)
	planSys := sys.String()
	if _, used := r.s.buildSkillSystemSuffix(b.PlanSkillIDs); len(used) > 0 {
		planSys += skillStoryboardGuardrailNote
	}
	chatRes, err := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   modelRef,
		Scene:      "canvas",
		Capability: "text",
		System:     planSys,
		SkillIDs:   b.PlanSkillIDs,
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
	// Unify into a single Theme field (no separate Text vs visual description, #307).
	var slides []BatchSlidePlan
	for i, sl := range parsed.Slides {
		theme := slideUnifiedTheme(sl)
		if theme == "" {
			theme = strings.TrimSpace(sl.Title)
		}
		if theme == "" {
			continue
		}
		if hasIntentionalHorizontalSpacing(it.Topic) {
			theme = restoreSourceLineWhitespace(it.Topic, theme)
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
			Text:      "",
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
		theme := fmt.Sprintf("围绕「%s」展开第 %d 个核心要点", it.Topic, i)
		if i == 0 {
			role = "cover"
			title = "封面"
			theme = fmt.Sprintf("小红书封面图：%s", it.Topic)
		} else if count >= 3 && i == count-1 {
			role = "summary"
			title = "总结清单"
			theme = fmt.Sprintf("「%s」总结清单与收藏互动提醒", it.Topic)
		}
		slides = append(slides, BatchSlidePlan{
			Index: i,
			Role:  role,
			Title: title,
			Theme: theme,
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

func (r *XHSBatchRunner) planSingleXHSSlide(ctx context.Context, b *XHSBatchDoc, idx, slideIdx int, opts PlanSingleSlideOptions) (BatchSlidePlan, error) {
	it := b.Items[idx]
	total := len(it.PlanSlides)
	oldSlide := it.PlanSlides[slideIdx]
	ipSpecs, _ := splitBatchRefs(b)
	hasIPRefs := len(ipSpecs) > 0
	ipMode := NormalizeIPRefMode(firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode))
	useIPPlanning := hasIPRefs && ipMode != IPRefModeNone

	targetRole := strings.TrimSpace(oldSlide.Role)
	if targetRole == "" {
		if slideIdx == 0 {
			targetRole = "cover"
		} else if total >= 3 && slideIdx == total-1 {
			targetRole = "summary"
		} else {
			targetRole = "body"
		}
	}

	var sys strings.Builder
	sys.WriteString("你是资深小红书图文内容策划主编。当前一篇多图笔记的分镜框架已基本就绪，请你**只针对指定的单独一页分镜**进行重新规划，其余各页已锁定不变。\n")
	sys.WriteString("硬性要求：\n")
	sys.WriteString(fmt.Sprintf("1. 当前目标页是第 %d/%d 页（P%d，页面角色 role=%s）。你只需输出这一页的新分镜，必须与紧邻上一页和下一页自然承接，严禁与前后页内容重复或撞车。\n", slideIdx+1, total, slideIdx+1, targetRole))
	sys.WriteString("2. 视觉构图、笔触、色调与版式交由生图模型结合画风和图型自行发挥，请勿写镜头角度或留白排版指令（如特写、镜头视角、画面留白放标题等），也不要拆成两个字段。**单张自包含铁律**：生图模型每次只看当前这一页，没有任何上下文！只输出：title（简短页签，<=10字）和 theme（统一按「主题：……\\n文案：……」格式：主题部分 40~90 字，必须写齐具体人物身份/角色名（严禁裸代词「她/他/两人/主角/对方」）、具体时间地点、可被画出来的动作神态与关键物件，不用写「开头吸引画面：」「封面：」等标签；文案部分给出呈现在该图上的精炼文案/金句/要点）。\n")
	if targetRole == "cover" || slideIdx == 0 {
		if isComicOrStoryText(b.Persona.Niche + " " + it.Topic) {
			sys.WriteString("3. 本页是漫画/故事第 1 幕开场：**严禁做封面主题图或大标题海报页**，请直接从故事第 1 幕真实剧情画面与动作开讲。\n")
		} else {
			sys.WriteString("3. 本页是小红书封面图（role=cover）：theme 中请直接给出更有点击欲、差异化的封面主题与主标题（可注明「小红书封面图：…」）。\n")
		}
	} else {
		sys.WriteString("3. 本页为内容页/总结页：theme 需语义自洽、干货具体，严禁写「小红书第X张卡片」「总主题」等元标注。\n")
	}
	if opts.Instruction != "" {
		sys.WriteString("4. **最高优先级**：必须严格落实下方【用户重规划要求】中的修改方向。\n")
	} else {
		sys.WriteString("4. 用户未指定具体修改词，请在保留本页在整篇结构中职责的前提下，换一个比【当前旧版分镜】更具体、更有吸引力的切入角度或表达方式，严禁原样照搬旧版。\n")
	}
	if useIPPlanning {
		sys.WriteString("5. 根据本页内容决定是否让固定 IP 出镜（输出 useRef: true/false 与 12 字内 refReason）。\n")
	}
	sys.WriteString(`严格只输出一个 JSON 对象，不要包含 Markdown 代码块或任何额外解释：
{"slide":{"role":"` + targetRole + `","title":"页签","theme":"主题：本页全新规划的纯叙事内容\n文案：呈现在该图上的精炼文案","useRef":true,"refReason":"理由"}}`)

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
	user.WriteString("【本篇选题】" + it.Topic + "\n")
	if it.Angle != "" {
		user.WriteString("【切入角度】" + it.Angle + "\n")
	}
	user.WriteString("\n【全篇分镜上下文脉络（其余页已锁定，请确保前后衔接且不重复）】\n")
	for i, s := range it.PlanSlides {
		tag := fmt.Sprintf("P%d", i+1)
		switch {
		case i == slideIdx-1:
			tag += "（紧邻上一页）"
		case i == slideIdx:
			tag = fmt.Sprintf("👉 P%d（当前待重规划页 · 旧版待替换）", i+1)
		case i == slideIdx+1:
			tag += "（紧邻下一页）"
		}
		user.WriteString(fmt.Sprintf("- %s [%s] %s：%s\n", tag, firstStr(s.Role, "body"), firstStr(s.Title, "分镜"), firstNRunes(slideUnifiedTheme(s), 180)))
	}
	if opts.Instruction != "" {
		user.WriteString("\n【用户重规划要求（最高优先级，必须落实）】\n" + opts.Instruction + "\n")
	}

	replanSys := sys.String()
	if _, used := r.s.buildSkillSystemSuffix(b.PlanSkillIDs); len(used) > 0 {
		replanSys += skillStoryboardGuardrailNote
	}
	chatRes, err := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(b.CopyConfig.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     replanSys,
		SkillIDs:   b.PlanSkillIDs,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return BatchSlidePlan{}, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	cand := stripJSONCandidate(raw)
	var wrapper struct {
		Slide  *BatchSlidePlan  `json:"slide"`
		Slides []BatchSlidePlan `json:"slides"`
	}
	var picked BatchSlidePlan
	if json.Unmarshal([]byte(cand), &wrapper) == nil && wrapper.Slide != nil && (strings.TrimSpace(wrapper.Slide.Theme) != "" || strings.TrimSpace(wrapper.Slide.Text) != "") {
		picked = *wrapper.Slide
	} else if len(wrapper.Slides) > 0 {
		picked = wrapper.Slides[0]
	} else {
		_ = json.Unmarshal([]byte(cand), &picked)
	}

	theme := slideUnifiedTheme(picked)
	if theme == "" {
		theme = strings.TrimSpace(picked.Title)
	}
	if theme == "" {
		return BatchSlidePlan{}, bad("模型未返回有效的单镜重规划内容，请重试")
	}
	if hasIntentionalHorizontalSpacing(it.Topic) {
		theme = restoreSourceLineWhitespace(it.Topic, theme)
	}
	role := firstStr(strings.TrimSpace(picked.Role), targetRole)
	out := BatchSlidePlan{
		Index:     slideIdx,
		Role:      role,
		Title:     firstStr(strings.TrimSpace(picked.Title), oldSlide.Title, fmt.Sprintf("P%d", slideIdx+1)),
		Theme:     theme,
		Text:      "",
		Layout:    firstStr(strings.TrimSpace(picked.Layout), oldSlide.Layout),
		UseRef:    picked.UseRef,
		RefReason: strings.TrimSpace(picked.RefReason),
	}
	// Apply batch IP ref mode policy consistently for this slide slot.
	tmp := make([]BatchSlidePlan, total)
	copy(tmp, it.PlanSlides)
	tmp[slideIdx] = out
	tmp = applyIPRefModeToSlides(tmp, ipMode, hasIPRefs)
	return tmp[slideIdx], nil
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
	var anchorBlock string
	var sceneFallback string
	var script novelScript
	isNovel := NormalizeWorkflowKind(b.WorkflowKind) == WorkflowKindNovelPromo
	if isNovel {
		script = parseNovelScript(it.SourceExcerpt, len(it.PlanSlides))
	}
	if isNovel && b.NovelBible != nil {
		novelSpecs, anchor, scFallback := script.slideAssetsWithSceneFallback(b.NovelBible, sl, im.Idx, firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode))
		slideSpecs = append(slideSpecs, novelSpecs...)
		anchor, scFallback = applySlideAutoAnchorOverrides(sl, strings.TrimSpace(sl.PromptOverride), anchor, scFallback)
		anchorBlock = anchor
		sceneFallback = scFallback
	} else if slideShouldUseIPRef(b, sl, im.Idx, len(it.PlanSlides), hasIPRefs) {
		slideSpecs = append(slideSpecs, ipSpecs...)
	}
	if len(globalSpecs) > 0 {
		for _, gs := range globalSpecs {
			if len(slideSpecs) >= 6 {
				break
			}
			slideSpecs = append(slideSpecs, gs)
		}
	}
	if im.Idx > 0 && b.EffectiveCoverVisualAnchor() && modelSupportsRefImages(b.VisualConfig.ModelRef) && len(slideSpecs) < 6 && !slideHasCharacterAssetRef(slideSpecs) {
		resolved := r.resolveTopicSlideImages(it)
		if len(resolved) > 0 && resolved[0] != nil && resolved[0].Status == "done" && resolved[0].Path != "" {
			cleanCover := strings.TrimSpace(resolved[0].Path)
			already := false
			for _, sp := range slideSpecs {
				if strings.EqualFold(filepath.Clean(firstStr(sp.Path, sp.LocalPath)), filepath.Clean(cleanCover)) {
					already = true
					break
				}
			}
			if !already {
				slideSpecs = append(slideSpecs, generateItemRef{
					Path:      cleanCover,
					LocalPath: cleanCover,
					Label:     "P1 首图样片",
					Role:      "首图版式与画风锚点",
				})
			}
		}
	}
	resolvedRefs, refDir, refMeta := resolveItemRefsAndDirective(nil, nil, generateItem{RefSpecs: slideSpecs}, "")
	spec.Refs = resolvedRefs

	// Retries reuse a fully assembled prompt (including lettering and style).
	// Add the missing beat to older jobs once, without replacing that prompt.
	siteTheme, _ := spec.SiteBody["theme"].(string)
	ordered := sl.PromptOverride == "" && (strings.Contains(firstStr(spec.Prompt, im.Prompt), prompt.ComicReadingOrder) || strings.Contains(siteTheme, prompt.ComicReadingOrder))
	if ordered {
		anchorBlock, refDir = "", ""
	}
	retryBase := func(raw string) string {
		base := stripRefDirectiveBlock(raw)
		if !sl.SkipAutoAnchor {
			base = stripNovelAnchorBlock(base)
		}
		if !sl.SkipAutoSceneAnchor {
			base = stripNovelSceneFallback(base)
		}
		if ordered {
			if strings.Contains(base, prompt.ComicReadingOrder) {
				if script.HasVisualStaging() && !strings.Contains(base, eventMarker) {
					if beat := script.mainVisual(im.Idx); beat != "" {
						base = insertBeforeComicTheme(base, beat)
					}
				}
				if sceneFallback != "" {
					base = insertBeforeComicTheme(base, sceneFallback)
				}
				return withComicReferences(base, comicReferenceKeys(refMeta))
			}
			return base
		}
		if strings.TrimSpace(sl.PromptOverride) != "" || strings.Contains(base, eventMarker) {
			return base
		}
		if beat := script.mainVisual(im.Idx); beat != "" {
			return beat + "\n\n" + base
		}
		return base
	}
	basePrompt := retryBase(firstStr(spec.Prompt, im.Prompt))
	var suffixParts []string
	if anchorBlock != "" {
		suffixParts = append(suffixParts, anchorBlock)
	}
	if refDir != "" {
		suffixParts = append(suffixParts, refDir)
	}
	suffix := strings.TrimSpace(strings.Join(suffixParts, "\n\n"))
	if suffix != "" {
		spec.Prompt = strings.TrimSpace(basePrompt + "\n\n" + suffix)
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
			cleanTheme := retryBase(rawTheme)
			if suffix != "" {
				spec.SiteBody["theme"] = strings.TrimSpace(cleanTheme + "\n\n" + suffix)
			} else {
				spec.SiteBody["theme"] = cleanTheme
			}
		}
		if rawP, ok := spec.SiteBody["prompt"].(string); ok && strings.TrimSpace(rawP) != "" {
			cleanP := retryBase(rawP)
			if suffix != "" {
				spec.SiteBody["prompt"] = strings.TrimSpace(cleanP + "\n\n" + suffix)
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

// buildSlideSeriesContext builds a clean umbrella-topic + page-role consistency
// directive for slide generation without leaking sibling slides' scene nouns into
// the image model prompt (#388).
func buildSlideSeriesContext(it BatchTopicItem, sIdx int) string {
	total := len(it.PlanSlides)
	if total < 2 {
		return ""
	}
	topic := firstNRunes(strings.TrimSpace(it.Topic), 80)
	if sIdx < 0 || sIdx >= total {
		if topic != "" {
			return fmt.Sprintf("所属套图总主题：《%s》（共 %d 页系列图文）", topic, total)
		}
		return fmt.Sprintf("共 %d 页系列图文", total)
	}
	sl := it.PlanSlides[sIdx]
	roleDesc := "内页干货分卡（保持与首图统一的标题字重层级、边框留白与配色纸感）"
	switch strings.TrimSpace(sl.Role) {
	case "cover":
		roleDesc = "首张封面主卡（醒目主标题视觉钩子，确立整套图文配色与排版基调）"
	case "summary":
		roleDesc = "末页总结收尾卡（延续整套图文版式与字形，适合清单归纳或收藏引导）"
	default:
		if sIdx == 0 {
			roleDesc = "首张封面主卡（醒目主标题视觉钩子，确立整套图文配色与排版基调）"
		}
	}
	if topic != "" {
		return fmt.Sprintf("所属套图总主题：《%s》｜当前位置：第 %d/%d 页 · %s", topic, sIdx+1, total, roleDesc)
	}
	return fmt.Sprintf("当前位置：第 %d/%d 页 · %s", sIdx+1, total, roleDesc)
}

// slideHasCharacterAssetRef reports whether a slide already attaches a character
// portrait/turnaround reference. Attaching a full P1 cover image alongside a
// character face reference causes high-fidelity face lock to collide with P1
// background/layout lock (#970).
func slideHasCharacterAssetRef(specs []generateItemRef) bool {
	for _, sp := range specs {
		role := strings.ToLower(strings.TrimSpace(sp.Role))
		src := strings.ToLower(strings.TrimSpace(sp.Source))
		assetID := strings.ToLower(strings.TrimSpace(sp.AssetID))
		if role == "角色长相" ||
			strings.Contains(role, "角色") ||
			strings.Contains(role, "character") ||
			strings.Contains(role, "人物") ||
			strings.Contains(role, "人像") ||
			src == "character" ||
			src == "ip_character" ||
			strings.HasPrefix(assetID, "char_") {
			return true
		}
	}
	return false
}

func buildSlideGenerateItem(b *XHSBatchDoc, it BatchTopicItem, sIdx int, coverAnchorPath string) generateItem {
	sl := it.PlanSlides[sIdx]
	ipSpecs, globalSpecs := splitBatchRefs(b)
	hasIPRefs := len(ipSpecs) > 0
	isNovel := NormalizeWorkflowKind(b.WorkflowKind) == WorkflowKindNovelPromo
	layout := firstStr(sl.Layout, b.VisualConfig.Layout, b.Persona.DefaultLayout)
	if isNovel {
		if b.FormatStrategy == FormatStrategySingleLayout && strings.TrimSpace(b.VisualConfig.Layout) != "" {
			layout = strings.TrimSpace(b.VisualConfig.Layout)
		} else if strings.TrimSpace(sl.Layout) != "" {
			layout = strings.TrimSpace(sl.Layout)
		} else if b.FormatStrategy == FormatStrategyCustom && b.CustomLayoutStrategy != nil {
			layout = b.CustomLayoutStrategy.ResolveForSlide("", sIdx, len(it.PlanSlides), "", nil)
		} else {
			layout = defaultLayoutForNovelVisualKind(sl.VisualKind, b.FormatStrategy, b.VisualConfig.Layout, sIdx, len(it.PlanSlides))
		}
	}
	ratio := firstStr(b.VisualConfig.Ratio, b.Persona.DefaultRatio, "3:4")
	mode := firstStr(b.VisualConfig.Mode, "graphic-text")
	comicNarr, comicBub := resolveSlideComicFlags(b, sl)
	var extraParts []string
	if b.VisualConfig.Whitespace != "" {
		extraParts = append(extraParts, "留白程度："+b.VisualConfig.Whitespace)
	}
	var slideSpecs []generateItemRef
	var script novelScript
	theme := effectiveSlideThemeForGeneration(sl, sIdx, len(it.PlanSlides), it.Topic, b.WorkflowKind)
	ordered := false
	if isNovel {
		mode = novelGraphicMode(b.VisualConfig.ComicGraphicText)
		sl.Index = sIdx
		script = parseNovelScript(it.SourceExcerpt, len(it.PlanSlides))
		var directive string
		theme, directive, ordered, comicNarr, comicBub = script.composition(sl, theme, comicNarr, comicBub)
		if len(script.pages) > 0 && !ordered {
			mode = "pure-image"
		}
		if directive != "" {
			extraParts = append(extraParts, directive)
		}
	}
	// A manual edit replaces the visible prompt, not the live cast,
	// prop and scene bindings. Keep those outside the editable text.
	override := ""
	if isNovel {
		override = strings.TrimSpace(sl.PromptOverride)
		if override != "" {
			extraParts = nil
		}
	}
	if isNovel && b.NovelBible != nil {
		novelSpecs, anchorBlock, sceneFallback := script.slideAssetsWithSceneFallback(b.NovelBible, sl, sIdx, firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode))
		slideSpecs = append(slideSpecs, novelSpecs...)
		anchorBlock, sceneFallback = applySlideAutoAnchorOverrides(sl, override, anchorBlock, sceneFallback)
		if anchorBlock != "" && (!ordered || override != "") {
			extraParts = append(extraParts, anchorBlock)
		} else if ordered && sceneFallback != "" {
			extraParts = append(extraParts, sceneFallback)
		}
	} else if slideShouldUseIPRef(b, sl, sIdx, len(it.PlanSlides), hasIPRefs) {
		slideSpecs = append(slideSpecs, ipSpecs...)
	}
	if len(globalSpecs) > 0 {
		for _, gs := range globalSpecs {
			if len(slideSpecs) >= 6 {
				break
			}
			slideSpecs = append(slideSpecs, gs)
		}
	}
	if sIdx > 0 && strings.TrimSpace(coverAnchorPath) != "" && len(slideSpecs) < 6 && !slideHasCharacterAssetRef(slideSpecs) {
		cleanCover := strings.TrimSpace(coverAnchorPath)
		already := false
		for _, sp := range slideSpecs {
			if strings.EqualFold(filepath.Clean(firstStr(sp.Path, sp.LocalPath)), filepath.Clean(cleanCover)) {
				already = true
				break
			}
		}
		if !already {
			slideSpecs = append(slideSpecs, generateItemRef{
				Path:      cleanCover,
				LocalPath: cleanCover,
				Label:     "P1 首图样片",
				Role:      "首图版式与画风锚点",
			})
		}
	}
	var slideRefs []string
	for _, sp := range slideSpecs {
		if p := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)); p != "" {
			slideRefs = append(slideRefs, p)
		}
	}
	slotIdx := sIdx
	return generateItem{
		orderedComicText:          ordered && override == "",
		SuppressGraphicTextSuffix: isNovel && mode != "graphic-text",
		customSlidePrompt:         override != "",
		Theme:                     firstStr(override, theme),
		Text:                      "", // unified into Theme so prompt.Build assembles structured fields like Create tab (#307)
		Style:                     it.ResolvedStyle,
		Style2:                    b.VisualConfig.Style2,
		Layout:                    layout,
		Color:                     b.VisualConfig.Color,
		Tone:                      b.VisualConfig.Tone,
		Mood:                      b.VisualConfig.Mood,
		Ratio:                     ratio,
		Mode:                      mode,
		ComicNarration:            comicNarr,
		ComicBubble:               comicBub,
		Extra:                     strings.Join(extraParts, "\n\n"),
		SlotIndex:                 &slotIdx,
		Refs:                      slideRefs,
		RefSpecs:                  slideSpecs,
	}
}

// resolveTopicSlideImages returns the active store.Image for each storyboard slide
// in slide order, preferring per-slide pinned ImageID over topic-level RunID (#307).
func (r *XHSBatchRunner) resolveTopicSlideImages(it BatchTopicItem) []*store.Image {
	if r.s == nil || r.s.DB == nil {
		return nil
	}
	runByIdx := map[int]store.Image{}
	var runImgs []store.Image
	if it.RunID != "" {
		if imgs, err := r.s.DB.Images(it.RunID); err == nil {
			runImgs = imgs
			for _, im := range imgs {
				runByIdx[im.Idx] = im
			}
		}
	}
	if len(it.PlanSlides) == 0 {
		out := make([]*store.Image, 0, len(runImgs))
		for i := range runImgs {
			cp := runImgs[i]
			out = append(out, &cp)
		}
		return out
	}
	out := make([]*store.Image, len(it.PlanSlides))
	for sIdx, sl := range it.PlanSlides {
		if sl.ImageID != "" {
			if im, err := r.s.DB.GetImage(sl.ImageID); err == nil {
				cp := im
				out[sIdx] = &cp
				continue
			}
		}
		if im, ok := runByIdx[sIdx]; ok {
			cp := im
			out[sIdx] = &cp
		}
	}
	return out
}

func (r *XHSBatchRunner) inspectImageIDs(runID string, imgIDs []string) (string, int, int, string, bool) {
	doneCnt, failedCnt := 0, 0
	lastErr := ""
	cbTrip := false
	for _, id := range imgIDs {
		if id == "" {
			continue
		}
		im, err := r.s.DB.GetImage(id)
		if err != nil {
			continue
		}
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

func (r *XHSBatchRunner) waitForImageIDs(ctx context.Context, runID string, imgIDs []string) (string, int, int, string, bool) {
	interval := r.pollInterval
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		active := 0
		for _, id := range imgIDs {
			if id == "" {
				continue
			}
			if im, err := r.s.DB.GetImage(id); err == nil {
				if im.Status == "queued" || im.Status == "running" {
					active++
				}
			}
		}
		if active == 0 {
			return r.inspectImageIDs(runID, imgIDs)
		}
		select {
		case <-ctx.Done():
			return runID, 0, 0, "", false
		case <-ticker.C:
		}
	}
}

func (r *XHSBatchRunner) runTopicImages(ctx context.Context, b *XHSBatchDoc, idx int) (runID string, doneCnt, failedCnt int, lastErr string, cbTrip bool, causeErr error) {
	it := b.Items[idx]
	runID = it.RunID

	// Check whether any slides already have pinned images (from single-slide generation, #307).
	hasPinnedSlides := false
	for _, sl := range it.PlanSlides {
		if sl.ImageID != "" {
			hasPinnedSlides = true
			break
		}
	}

	if runID != "" && !hasPinnedSlides {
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
					rID, dCnt, fCnt, lErr, cb := r.inspectRunImages(runID)
					return rID, dCnt, fCnt, lErr, cb, nil
				}
				rID, dCnt, fCnt, lErr, cb := r.waitForRunImages(ctx, runID)
				return rID, dCnt, fCnt, lErr, cb, nil
			}
		} else {
			runID = ""
		}
	}

	// Slide-aware incremental generation (#307): skip slides that already have a
	// completed image (e.g. from single-slide cover testing), retry/replace only
	// missing or failed slides so credits are never wasted.
	resolved := r.resolveTopicSlideImages(it)
	var missingSlideIdxs []int
	var trackIDs []string
	hasActive := false
	for sIdx := range it.PlanSlides {
		var cur *store.Image
		if sIdx < len(resolved) {
			cur = resolved[sIdx]
		}
		if cur != nil && cur.Status == "done" && cur.Path != "" {
			trackIDs = append(trackIDs, cur.ID)
			continue
		}
		if cur != nil && (cur.Status == "queued" || cur.Status == "running") {
			trackIDs = append(trackIDs, cur.ID)
			hasActive = true
			continue
		}
		missingSlideIdxs = append(missingSlideIdxs, sIdx)
	}

	if len(missingSlideIdxs) == 0 {
		if runID == "" {
			for _, sl := range it.PlanSlides {
				if sl.ImageRunID != "" {
					runID = sl.ImageRunID
					break
				}
			}
		}
		if hasActive {
			rID, dCnt, fCnt, lErr, cb := r.waitForImageIDs(ctx, runID, trackIDs)
			return rID, dCnt, fCnt, lErr, cb, nil
		}
		rID, dCnt, fCnt, lErr, cb := r.inspectImageIDs(runID, trackIDs)
		return rID, dCnt, fCnt, lErr, cb, nil
	}

	topicSub := sanitizeName(firstNRunes(firstStr(it.Topic, fmt.Sprintf("笔记%02d", it.Index+1)), 22))
	if topicSub == "" {
		topicSub = fmt.Sprintf("笔记%02d", it.Index+1)
	}
	seriesOutline := slideSeriesContext(b, it, -1)
	coverAnchorPath := ""
	if len(resolved) > 0 && resolved[0] != nil && resolved[0].Status == "done" && resolved[0].Path != "" {
		coverAnchorPath = resolved[0].Path
	}

	// Two-phase Cover-Anchored Generation (#388): when enabled and supported by the
	// image model, generate P1 (cover) first so P2..Pn inherit its rendered layout & style.
	needCoverPhase := b.EffectiveCoverVisualAnchor() &&
		len(it.PlanSlides) >= 2 &&
		modelSupportsRefImages(b.VisualConfig.ModelRef) &&
		coverAnchorPath == "" &&
		len(missingSlideIdxs) > 1 &&
		missingSlideIdxs[0] == 0

	if needCoverPhase {
		coverItem := buildSlideGenerateItem(b, it, 0, "")
		coverReq := generateRequest{
			Mode:            "canvas",
			Title:           firstNRunes(fmt.Sprintf("%s · P1", it.Topic), 36),
			OriginalRequest: it.Topic,
			ModelRef:        b.VisualConfig.ModelRef,
			Resolution:      firstStr(b.VisualConfig.Resolution, "1k"),
			Quality:         b.VisualConfig.Quality,
			Confirmed:       true,
			GroupID:         b.ID,
			GroupTitle:      firstStr(b.Title, b.Persona.Name, "小红书批量笔记"),
			OutputRelDir:    batchOutputRelDir(b),
			OutputSubDir:    fmt.Sprintf("%02d_%s", it.Index+1, topicSub),
			SubRun:          strings.TrimSpace(it.RunID) != "",
			SeriesOutline:   slideSeriesContext(b, it, 0),
			Items:           []generateItem{coverItem},
		}
		coverRes, cErr := r.s.executeGenerate(ctx, coverReq)
		if cErr != nil {
			return runID, len(trackIDs), len(missingSlideIdxs), cErr.Error(), isCircuitBreakerError(cErr), cErr
		}
		var coverRunID string
		if runObj, ok := coverRes["run"].(*store.Run); ok && runObj != nil {
			coverRunID = runObj.ID
		}
		if coverRunID == "" {
			return runID, len(trackIDs), len(missingSlideIdxs), "提交首图任务未返回 runId", false, nil
		}
		if runID == "" {
			runID = coverRunID
		}
		coverImgs, _ := r.s.DB.Images(coverRunID)
		if len(coverImgs) > 0 {
			coverImgID := coverImgs[0].ID
			_, _ = r.updateItem(b.ID, it.ID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
				if item.RunID == "" {
					item.RunID = runID
				}
				if len(item.PlanSlides) > 0 {
					item.PlanSlides[0].ImageID = coverImgID
					item.PlanSlides[0].ImageRunID = coverRunID
				}
			})
			_, cDone, cFailed, cLastErr, cTrip := r.waitForImageIDs(ctx, runID, []string{coverImgID})
			if cFailed > 0 || cDone == 0 {
				return runID, len(trackIDs), len(missingSlideIdxs), firstStr(cLastErr, "首图生成未完成"), cTrip, nil
			}
			if freshCover, gErr := r.s.DB.GetImage(coverImgID); gErr == nil && freshCover.Path != "" {
				coverAnchorPath = freshCover.Path
			}
			trackIDs = append(trackIDs, coverImgID)
			missingSlideIdxs = missingSlideIdxs[1:]
			hasPinnedSlides = true
		}
	}

	items := make([]generateItem, 0, len(missingSlideIdxs))
	for _, sIdx := range missingSlideIdxs {
		anchor := ""
		if b.EffectiveCoverVisualAnchor() && modelSupportsRefImages(b.VisualConfig.ModelRef) {
			anchor = coverAnchorPath
		}
		items = append(items, buildSlideGenerateItem(b, it, sIdx, anchor))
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
		SubRun:          (len(missingSlideIdxs) < len(it.PlanSlides) && strings.TrimSpace(it.RunID) != "") || hasPinnedSlides,
		SeriesOutline:   seriesOutline,
		// Leave top-level Refs empty so executeGenerate never leaks IP refs onto useRef=false slides.
		Items: items,
	}

	res, err := r.s.executeGenerate(ctx, req)
	if err != nil {
		return runID, len(trackIDs), len(items), err.Error(), isCircuitBreakerError(err), err
	}
	newRunID := ""
	if runObj, ok := res["run"].(*store.Run); ok && runObj != nil {
		newRunID = runObj.ID
	}
	if newRunID == "" {
		return runID, len(trackIDs), len(items), "提交生图任务未返回 runId", false, nil
	}
	if runID == "" || !hasPinnedSlides {
		runID = newRunID
	}
	newImgs, _ := r.s.DB.Images(newRunID)
	slideBindings := map[int]store.Image{}
	for pos, sIdx := range missingSlideIdxs {
		if pos < len(newImgs) {
			slideBindings[sIdx] = newImgs[pos]
			trackIDs = append(trackIDs, newImgs[pos].ID)
		}
	}
	// Persist runID and per-slide ImageID checkpoints immediately so crash/restart never double-submits.
	_, _ = r.updateItem(b.ID, it.ID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
		item.RunID = runID
		for sIdx, im := range slideBindings {
			if sIdx >= 0 && sIdx < len(item.PlanSlides) {
				item.PlanSlides[sIdx].ImageID = im.ID
				item.PlanSlides[sIdx].ImageRunID = newRunID
			}
		}
	})
	if len(trackIDs) > 0 && hasPinnedSlides {
		rID, dCnt, fCnt, lErr, cb := r.waitForImageIDs(ctx, runID, trackIDs)
		return rID, dCnt, fCnt, lErr, cb, nil
	}
	rID, dCnt, fCnt, lErr, cb := r.waitForRunImages(ctx, newRunID)
	return rID, dCnt, fCnt, lErr, cb, nil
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
	for sIdx, sl := range it.PlanSlides {
		slides = append(slides, canvasCopySlideItem{
			Theme:  effectiveSlideThemeForWorkflow(sl, sIdx, b.WorkflowKind),
			Text:   "",
			Style:  it.ResolvedStyle,
			Layout: firstStr(sl.Layout, b.VisualConfig.Layout),
			Ratio:  firstStr(b.VisualConfig.Ratio, "3:4"),
		})
	}
	var reqParts []string
	if NormalizeWorkflowKind(b.WorkflowKind) == WorkflowKindNovelPromo {
		reqParts = append(reqParts, "内容类型：高完读率小说漫画推文导读（开篇强冲突钩子留人，中段高张力节奏铺垫，结尾必须停在悬念断章处引发追更评论，严禁剧透最终结局）")
		if b.NovelBible != nil {
			if b.NovelBible.Title != "" {
				reqParts = append(reqParts, "小说书名/代号：《"+b.NovelBible.Title+"》")
			}
			if b.NovelBible.Genre != "" {
				reqParts = append(reqParts, "题材类型："+b.NovelBible.Genre)
			}
			pov := NormalizeNovelPOV(b.NovelBible.NarrativePOV)
			reqParts = append(reqParts, "叙事口吻："+novelPOVLabel(pov))
			reqParts = append(reqParts, novelPOVPromptGuide(pov, b.NovelBible, "copy"))
		}
		if it.OpeningHook != "" {
			reqParts = append(reqParts, "开篇抓人钩子（开头前两句直接抛冲突或反常细节）："+it.OpeningHook)
		}
		if it.Payoff != "" {
			reqParts = append(reqParts, "本集阶段兑现（正文须砸实这一结果，先喂肉再留钩）："+it.Payoff)
		}
		if it.Cliffhanger != "" {
			reqParts = append(reqParts, "本集结尾断章钩子（禁止万能空话，紧扣此具体悬念收束）："+it.Cliffhanger)
		}
		if it.Suspense != "" {
			reqParts = append(reqParts, "长线暗线伏笔（可顺手留白吊胃口）："+it.Suspense)
		}
		reqParts = append(reqParts, "去套话硬约束：禁止「眼神一冷」「死死攥拳」「嘴角勾起冷笑」「更大的危机才刚开始」「命运的齿轮开始转动」等模板空话，用具体细节、动作与带锋芒的短句写正文")
		reqParts = append(reqParts, "推荐标签方向：包含 #小说推文 #漫画推文 及对应题材标签")
	}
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
	resolved := r.resolveTopicSlideImages(it)
	var refs []postImageRef
	hasFailed := false
	for _, im := range resolved {
		if im == nil {
			hasFailed = true
			continue
		}
		if im.Status == "done" && im.Path != "" {
			refs = append(refs, postImageRef{RunID: firstStr(im.RunID, it.RunID), ImageID: im.ID})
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
