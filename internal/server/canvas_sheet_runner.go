package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	canvasSheetJobsMaxItems       = 2000
	canvasSheetJobsMaxConcurrency = 10
	canvasSheetJobsMaxEvents      = 24
)

type canvasSheetJobItem struct {
	RowID      string       `json:"rowId"`
	RowIndex   int          `json:"rowIndex"`
	Group      string       `json:"group,omitempty"`
	FileName   string       `json:"fileName,omitempty"`
	Title      string       `json:"title,omitempty"`
	Item       generateItem `json:"item"`
	Status     string       `json:"status"` // pending | running | done | failed | skipped
	Attempts   int          `json:"attempts,omitempty"`
	RunID      string       `json:"runId,omitempty"`
	ImageID    string       `json:"imageId,omitempty"`
	ImagePath  string         `json:"imagePath,omitempty"`
	ThumbPath  string         `json:"thumbPath,omitempty"`
	Error      string         `json:"error,omitempty"`
	ErrorCode  string         `json:"errorCode,omitempty"`
	ErrorExtra map[string]any `json:"errorExtra,omitempty"`
	DurationMs int64          `json:"durationMs,omitempty"`
	UpdatedAt  string       `json:"updatedAt,omitempty"`
}

type canvasSheetJobEvent struct {
	At      string `json:"at"`
	RowID   string `json:"rowId,omitempty"`
	RowIdx  int    `json:"rowIndex,omitempty"`
	Kind    string `json:"kind"` // started | done | failed | retry | paused | resumed | stopped
	Message string `json:"message"`
}

type canvasSheetJobData struct {
	ID            string                `json:"id"`
	CanvasDocID   string                `json:"canvasDocId,omitempty"`
	ParamsNodeID  string                `json:"paramsNodeId,omitempty"`
	OutputNodeID  string                `json:"outputNodeId,omitempty"`
	Title         string                `json:"title"`
	OutputRelDir  string                `json:"outputRelDir,omitempty"`
	OutputDir     string                `json:"outputDir,omitempty"`
	ModelRef      string                `json:"modelRef"`
	Resolution    string                `json:"resolution"`
	Concurrency   int                   `json:"concurrency"`
	RunMode       string                `json:"runMode,omitempty"` // trial | all | selected | failed
	Status        string                `json:"status"`            // running | paused | done | stopped | error
	Total         int                   `json:"total"`
	Completed     int                   `json:"completed"`
	Failed        int                   `json:"failed"`
	Running       int                   `json:"running"`
	Pending       int                   `json:"pending"`
	ActiveRowIDs  []string              `json:"activeRowIds,omitempty"`
	ActiveLabels  []string              `json:"activeLabels,omitempty"`
	StartedAt     string                `json:"startedAt,omitempty"`
	FinishedAt    string                `json:"finishedAt,omitempty"`
	ElapsedMs     int64                 `json:"elapsedMs"`
	AvgItemMs     int64                 `json:"avgItemMs"`
	EtaMs         int64                 `json:"etaMs"`
	ThroughputMin  float64               `json:"throughputPerMin"`
	LastError      string                `json:"lastError,omitempty"`
	LastErrorCode  string                `json:"lastErrorCode,omitempty"`
	LastErrorExtra map[string]any        `json:"lastErrorExtra,omitempty"`
	RecentEvents   []canvasSheetJobEvent `json:"recentEvents,omitempty"`
	Items         []canvasSheetJobItem  `json:"items"`
}

type canvasSheetJob struct {
	canvasSheetJobData
	mu          sync.Mutex
	cancel      context.CancelFunc
	pauseFlag   bool
	stopFlag    bool
	runStart    time.Time
	accumMs     int64
	activeImgID map[string]string // rowId -> imageId currently in flight
}

type canvasSheetStartItemInput struct {
	RowID    string       `json:"rowId"`
	RowIndex int          `json:"rowIndex"`
	Group    string       `json:"group"`
	FileName string       `json:"fileName,omitempty"`
	Title    string       `json:"title"`
	Item     generateItem `json:"item"`
}

type canvasSheetStartReq struct {
	CanvasDocID  string                      `json:"canvasDocId"`
	ParamsNodeID string                      `json:"paramsNodeId"`
	OutputNodeID string                      `json:"outputNodeId"`
	Title        string                      `json:"title"`
	OutputRelDir string                      `json:"outputRelDir"`
	ModelRef     string                      `json:"modelRef"`
	Resolution   string                      `json:"resolution"`
	Concurrency  int                         `json:"concurrency"`
	RunMode      string                      `json:"runMode"` // trial | all | selected | failed
	TrialCount   int                         `json:"trialCount"`
	Items        []canvasSheetStartItemInput `json:"items"`
}

type canvasSheetResumeReq struct {
	RetryFailed bool     `json:"retryFailed"`
	RowIDs      []string `json:"rowIds"`
	Concurrency int      `json:"concurrency"`
	ModelRef    string   `json:"modelRef"`
	Resolution  string   `json:"resolution"`
}

type canvasSheetExportRowInput struct {
	RowID     string `json:"rowId"`
	RowIndex  int    `json:"rowIndex"`
	Group     string `json:"group"`
	FileName  string `json:"fileName,omitempty"`
	Title     string `json:"title"`
	Prompt    string `json:"prompt"`
	Text      string `json:"text"`
	Status    string `json:"status"`
	Starred   bool   `json:"starred"`
	ImagePath string `json:"imagePath"`
}

type canvasSheetExportReq struct {
	Title        string                      `json:"title"`
	GroupSubdirs bool                        `json:"groupSubdirs"`
	OnlyStarred  bool                        `json:"onlyStarred"`
	NameTemplate string                      `json:"nameTemplate"` // default "{index}_{group}_{title}"
	Rows         []canvasSheetExportRowInput `json:"rows"`
}

var (
	canvasSheetJobsMu sync.Mutex
	canvasSheetJobs   = map[string]*canvasSheetJob{}
	reUnsafeFilename  = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)
)

func canvasSheetJobsDir() string {
	dir := filepath.Join(appdir.Root(), "canvas_sheet_jobs")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func canvasSheetJobFilePath(id string) string {
	clean := strings.TrimSpace(id)
	clean = reUnsafeFilename.ReplaceAllString(clean, "_")
	return filepath.Join(canvasSheetJobsDir(), clean+".json")
}

func sanitizeSheetPathSegment(s string, maxRunes int) string {
	t := strings.TrimSpace(s)
	t = reUnsafeFilename.ReplaceAllString(t, "_")
	t = strings.Trim(t, ". _")
	if t == "" {
		return ""
	}
	if maxRunes > 0 {
		r := []rune(t)
		if len(r) > maxRunes {
			t = strings.TrimRight(string(r[:maxRunes]), ". _")
		}
	}
	return t
}

func (j *canvasSheetJob) recalcLocked() {
	var completed, failed, running, pending int
	var durSum, durCnt int64
	activeIDs := make([]string, 0, j.Concurrency)
	activeLabels := make([]string, 0, j.Concurrency)
	for _, it := range j.Items {
		switch it.Status {
		case "done":
			completed++
			if it.DurationMs > 0 {
				durSum += it.DurationMs
				durCnt++
			}
		case "failed":
			failed++
		case "running":
			running++
			activeIDs = append(activeIDs, it.RowID)
			lbl := firstStr(strings.TrimSpace(it.Title), firstNRunes(strings.TrimSpace(it.Item.Theme), 18), it.RowID)
			activeLabels = append(activeLabels, fmt.Sprintf("#%d · %s", it.RowIndex, lbl))
		case "pending":
			pending++
		}
	}
	j.Total = len(j.Items)
	j.Completed = completed
	j.Failed = failed
	j.Running = running
	j.Pending = pending
	j.ActiveRowIDs = activeIDs
	j.ActiveLabels = activeLabels

	elapsed := j.accumMs
	if j.Status == "running" && !j.runStart.IsZero() {
		elapsed += time.Since(j.runStart).Milliseconds()
	}
	j.ElapsedMs = elapsed

	if durCnt > 0 {
		j.AvgItemMs = durSum / durCnt
	} else {
		j.AvgItemMs = 0
	}
	remaining := pending + running
	if remaining > 0 && j.AvgItemMs > 0 && j.Status == "running" {
		conc := j.Concurrency
		if conc < 1 {
			conc = 1
		}
		effConc := math.Min(float64(conc), float64(remaining))
		if effConc < 1 {
			effConc = 1
		}
		j.EtaMs = int64(math.Round(float64(remaining) * float64(j.AvgItemMs) / effConc))
	} else {
		j.EtaMs = 0
	}
	if elapsed >= 2000 && completed > 0 {
		j.ThroughputMin = math.Round((float64(completed)/(float64(elapsed)/60000.0))*10) / 10
	} else {
		j.ThroughputMin = 0
	}
}

func (j *canvasSheetJob) pushEventLocked(kind, rowID string, rowIdx int, msg string) {
	ev := canvasSheetJobEvent{
		At:      time.Now().Format("15:04:05"),
		RowID:   rowID,
		RowIdx:  rowIdx,
		Kind:    kind,
		Message: msg,
	}
	j.RecentEvents = append(j.RecentEvents, ev)
	if len(j.RecentEvents) > canvasSheetJobsMaxEvents {
		j.RecentEvents = j.RecentEvents[len(j.RecentEvents)-canvasSheetJobsMaxEvents:]
	}
}

func (j *canvasSheetJob) snapshot() canvasSheetJobData {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.recalcLocked()
	cp := j.canvasSheetJobData
	cp.ActiveRowIDs = append([]string(nil), j.ActiveRowIDs...)
	cp.ActiveLabels = append([]string(nil), j.ActiveLabels...)
	cp.RecentEvents = append([]canvasSheetJobEvent(nil), j.RecentEvents...)
	cp.LastErrorExtra = cloneExtraMap(j.LastErrorExtra)
	cp.Items = make([]canvasSheetJobItem, len(j.Items))
	copy(cp.Items, j.Items)
	for i := range cp.Items {
		cp.Items[i].ErrorExtra = cloneExtraMap(cp.Items[i].ErrorExtra)
	}
	return cp
}

func saveCanvasSheetJobToDisk(snap canvasSheetJobData) {
	p := canvasSheetJobFilePath(snap.ID)
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

func loadCanvasSheetJob(id string) (*canvasSheetJob, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, bad("缺少批量作业 ID")
	}
	canvasSheetJobsMu.Lock()
	if j, ok := canvasSheetJobs[id]; ok {
		canvasSheetJobsMu.Unlock()
		return j, nil
	}
	canvasSheetJobsMu.Unlock()

	raw, err := os.ReadFile(canvasSheetJobFilePath(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, notFound("未找到对应的批量出图作业")
		}
		return nil, err
	}
	var loadedData canvasSheetJobData
	if err := json.Unmarshal(raw, &loadedData); err != nil {
		return nil, fmt.Errorf("批量作业记录已损坏：%w", err)
	}
	loaded := canvasSheetJob{canvasSheetJobData: loadedData}
	// If the process crashed while status was "running", recover cleanly into "paused".
	if loaded.Status == "running" {
		loaded.Status = "paused"
		for i := range loaded.Items {
			if loaded.Items[i].Status == "running" {
				loaded.Items[i].Status = "pending"
			}
		}
	}
	loaded.accumMs = loaded.ElapsedMs
	loaded.activeImgID = map[string]string{}
	loaded.recalcLocked()

	canvasSheetJobsMu.Lock()
	if existing, ok := canvasSheetJobs[id]; ok {
		canvasSheetJobsMu.Unlock()
		return existing, nil
	}
	canvasSheetJobs[id] = &loaded
	canvasSheetJobsMu.Unlock()
	return &loaded, nil
}

func isTransientSheetGenErr(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	if strings.Contains(low, "content_policy") ||
		strings.Contains(low, "content policy") ||
		strings.Contains(low, "content safety") ||
		strings.Contains(low, "内容安全") ||
		strings.Contains(low, "安全过滤") ||
		strings.Contains(low, "修改提示词") ||
		strings.Contains(low, "cooldown") ||
		strings.Contains(low, "冷却") ||
		strings.Contains(low, "余额") ||
		strings.Contains(low, "今日免费") ||
		strings.Contains(low, "次数已达上限") ||
		strings.Contains(low, "insufficient") ||
		strings.Contains(low, "asset_locked") ||
		strings.Contains(low, "resource_locked") ||
		strings.Contains(low, "尚未解锁") ||
		strings.Contains(low, "积分不足") {
		return false
	}
	return strings.Contains(low, "429") ||
		strings.Contains(low, "rate limit") ||
		strings.Contains(low, "too many") ||
		strings.Contains(low, "繁忙") ||
		strings.Contains(low, "限流") ||
		strings.Contains(low, "timeout") ||
		strings.Contains(low, "超时") ||
		strings.Contains(low, "connection reset")
}

func (s *Server) runCanvasSheetItem(ctx context.Context, job *canvasSheetJob, itemIdx int) {
	job.mu.Lock()
	it := job.Items[itemIdx]
	modelRef := job.ModelRef
	resolution := job.Resolution
	title := job.Title
	docID := job.CanvasDocID
	outputRelDir := job.OutputRelDir
	job.mu.Unlock()

	itemStart := time.Now()
	maxAttempts := 3
	var lastErr string
	var lastErrObj error
	var doneRunID, doneImgID, donePath, doneThumb, doneDir string

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			lastErr = "已终止"
			lastErrObj = nil
			break
		}
		job.mu.Lock()
		job.Items[itemIdx].Attempts = attempt
		job.mu.Unlock()

		runTitle := fmt.Sprintf("%s #%d", firstNRunes(firstStr(title, "批量出图"), 20), it.RowIndex)
		genRes, err := s.executeGenerate(ctx, generateRequest{
			Mode:            "canvas",
			Title:           runTitle,
			GroupID:         docID,
			GroupTitle:      firstStr(title, "画布批量工作流"),
			OutputRelDir:    outputRelDir,
			ModelRef:        modelRef,
			Resolution:      resolution,
			Confirmed:       true,
			OriginalRequest: it.Item.Theme,
			Items:           []generateItem{it.Item},
		})
		if err != nil {
			lastErr = err.Error()
			lastErrObj = err
			if attempt < maxAttempts && !isAssetBatchGenFatalErr(err) && isTransientSheetGenErr(lastErr) && ctx.Err() == nil {
				job.mu.Lock()
				job.pushEventLocked("retry", it.RowID, it.RowIndex, fmt.Sprintf("↻ #%d 遇到限流/波动，第 %d 次退避重试", it.RowIndex, attempt))
				job.mu.Unlock()
				waitDur := time.Duration(attempt*3) * time.Second
				select {
				case <-ctx.Done():
					lastErr = "已终止"
				case <-time.After(waitDur):
				}
				continue
			}
			break
		}

		runObj, _ := genRes["run"].(*store.Run)
		if runObj == nil || runObj.ID == "" {
			lastErr = "未创建有效生图任务"
			break
		}
		if d := strings.TrimSpace(asString(genRes["dir"])); d != "" {
			doneDir = d
		}
		if rel := strings.TrimSpace(asString(genRes["outputRelDir"])); rel != "" && outputRelDir == "" {
			outputRelDir = rel
		}

		var imgID string
		if imgs, _ := s.DB.Images(runObj.ID); len(imgs) > 0 {
			imgID = imgs[0].ID
			job.mu.Lock()
			if job.activeImgID == nil {
				job.activeImgID = map[string]string{}
			}
			job.activeImgID[it.RowID] = imgID
			job.Items[itemIdx].RunID = runObj.ID
			job.Items[itemIdx].ImageID = imgID
			job.mu.Unlock()
		}

		waitCtx, waitCancel := context.WithTimeout(ctx, 260*time.Second)
		pollDur := 250 * time.Millisecond
		if s.XHSBatch != nil && s.XHSBatch.pollInterval > 0 && s.XHSBatch.pollInterval < pollDur {
			pollDur = s.XHSBatch.pollInterval
		}
		ticker := time.NewTicker(pollDur)
		var pollStatus, pollErr, pollPath, pollThumb string
	pollLoop:
		for {
			imgs, _ := s.DB.Images(runObj.ID)
			if len(imgs) > 0 {
				im := imgs[0]
				imgID = im.ID
				if im.Status == "done" && strings.TrimSpace(im.Path) != "" {
					pollStatus = "done"
					pollPath = im.Path
					pollThumb = firstStr(strings.TrimSpace(im.Thumb), im.Path)
					break pollLoop
				}
				if im.Status == "failed" || im.Status == "canceled" {
					pollStatus = im.Status
					pollErr = firstStr(strings.TrimSpace(im.Error), "图片生成失败")
					break pollLoop
				}
			}
			select {
			case <-waitCtx.Done():
				if ctx.Err() != nil {
					if imgID != "" && s.Jobs != nil {
						_ = s.Jobs.Cancel(imgID)
					}
					pollStatus = "canceled"
					pollErr = "已终止"
				} else {
					pollStatus = "failed"
					pollErr = "等待生图超时"
				}
				break pollLoop
			case <-ticker.C:
			}
		}
		ticker.Stop()
		waitCancel()

		if pollStatus == "done" {
			doneRunID = runObj.ID
			doneImgID = imgID
			donePath = pollPath
			doneThumb = pollThumb
			lastErr = ""
			break
		}
		lastErr = firstStr(pollErr, "生图失败")
		if pollStatus == "canceled" || ctx.Err() != nil {
			break
		}
		if attempt < maxAttempts && isTransientSheetGenErr(lastErr) {
			job.mu.Lock()
			job.pushEventLocked("retry", it.RowID, it.RowIndex, fmt.Sprintf("↻ #%d 生成波动，正在第 %d 次重试", it.RowIndex, attempt))
			job.mu.Unlock()
			select {
			case <-ctx.Done():
				lastErr = "已终止"
			case <-time.After(time.Duration(attempt*3) * time.Second):
			}
			continue
		}
		break
	}

	durMs := time.Since(itemStart).Milliseconds()
	job.mu.Lock()
	delete(job.activeImgID, it.RowID)
	if doneDir != "" && job.OutputDir == "" {
		job.OutputDir = doneDir
	}
	if outputRelDir != "" && job.OutputRelDir == "" {
		job.OutputRelDir = outputRelDir
	}
	if donePath != "" {
		job.Items[itemIdx].Status = "done"
		job.Items[itemIdx].RunID = doneRunID
		job.Items[itemIdx].ImageID = doneImgID
		job.Items[itemIdx].ImagePath = donePath
		job.Items[itemIdx].ThumbPath = doneThumb
		job.Items[itemIdx].Error = ""
		job.Items[itemIdx].ErrorCode = ""
		job.Items[itemIdx].ErrorExtra = nil
		job.Items[itemIdx].DurationMs = durMs
		job.Items[itemIdx].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		lbl := firstStr(strings.TrimSpace(it.Title), firstNRunes(strings.TrimSpace(it.Item.Theme), 14), it.RowID)
		job.pushEventLocked("done", it.RowID, it.RowIndex, fmt.Sprintf("✓ #%d %s 完成 (%.1fs)", it.RowIndex, lbl, float64(durMs)/1000.0))
	} else if job.stopFlag || ctx.Err() != nil {
		// Revert stopped in-flight item back to pending so resume picks it up cleanly.
		job.Items[itemIdx].Status = "pending"
		job.Items[itemIdx].Error = ""
		job.Items[itemIdx].ErrorCode = ""
		job.Items[itemIdx].ErrorExtra = nil
		job.Items[itemIdx].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	} else {
		errCode, errExtra := extractStructuredError(lastErrObj, s.siteBaseURL())
		job.Items[itemIdx].Status = "failed"
		job.Items[itemIdx].Error = firstStr(lastErr, "生图失败")
		job.Items[itemIdx].ErrorCode = errCode
		job.Items[itemIdx].ErrorExtra = errExtra
		job.Items[itemIdx].DurationMs = durMs
		job.Items[itemIdx].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		job.LastError = job.Items[itemIdx].Error
		job.LastErrorCode = errCode
		job.LastErrorExtra = cloneExtraMap(errExtra)
		job.pushEventLocked("failed", it.RowID, it.RowIndex, fmt.Sprintf("✕ #%d 失败：%s", it.RowIndex, firstNRunes(job.Items[itemIdx].Error, 32)))
		if isAssetBatchGenFatalErr(lastErrObj) {
			job.pauseFlag = true
		}
	}
	job.recalcLocked()
	job.mu.Unlock()
	saveCanvasSheetJobToDisk(job.snapshot())
}

func (s *Server) launchCanvasSheetWorkers(job *canvasSheetJob) {
	ctx, cancel := context.WithCancel(context.Background())
	job.mu.Lock()
	job.cancel = cancel
	job.pauseFlag = false
	job.stopFlag = false
	job.Status = "running"
	if job.StartedAt == "" {
		job.StartedAt = time.Now().UTC().Format(time.RFC3339)
	}
	job.FinishedAt = ""
	job.runStart = time.Now()
	conc := job.Concurrency
	if conc < 1 {
		conc = 1
	} else if conc > canvasSheetJobsMaxConcurrency {
		conc = canvasSheetJobsMaxConcurrency
	}
	job.Concurrency = conc
	job.recalcLocked()
	job.mu.Unlock()
	saveCanvasSheetJobToDisk(job.snapshot())

	go func() {
		defer cancel()
		var wg sync.WaitGroup
		for w := 0; w < conc; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					job.mu.Lock()
					if job.pauseFlag || job.stopFlag || ctx.Err() != nil {
						job.mu.Unlock()
						return
					}
					nextIdx := -1
					for i := range job.Items {
						if job.Items[i].Status == "pending" {
							job.Items[i].Status = "running"
							job.Items[i].Error = ""
							nextIdx = i
							break
						}
					}
					if nextIdx >= 0 {
						job.recalcLocked()
					}
					job.mu.Unlock()
					if nextIdx < 0 {
						return
					}
					s.runCanvasSheetItem(ctx, job, nextIdx)
				}
			}()
		}
		wg.Wait()

		job.mu.Lock()
		if !job.runStart.IsZero() {
			job.accumMs += time.Since(job.runStart).Milliseconds()
			job.runStart = time.Time{}
		}
		job.cancel = nil
		if job.stopFlag {
			job.Status = "stopped"
			job.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			job.pushEventLocked("stopped", "", 0, "⏹ 批量任务已终止（已完成图片已保存）")
		} else if job.pauseFlag {
			job.Status = "paused"
			job.pushEventLocked("paused", "", 0, "⏸ 批量任务已暂停，可随时断点续跑")
		} else {
			job.Status = "done"
			job.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			if job.Completed == 0 && job.Failed > 0 {
				job.Status = "error"
			}
			job.pushEventLocked("done", "", 0, fmt.Sprintf("🎉 本批执行结束：成功 %d · 失败 %d", job.Completed, job.Failed))
		}
		job.recalcLocked()
		job.mu.Unlock()
		saveCanvasSheetJobToDisk(job.snapshot())
	}()
}

// POST /api/canvas/sheet-jobs/start (#839)
func (s *Server) canvasSheetJobStart(w http.ResponseWriter, r *http.Request) (any, error) {
	var req canvasSheetStartReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Items) == 0 {
		return nil, bad("没有可执行的出图行，请先勾选至少 1 行有效主题")
	}
	if len(req.Items) > canvasSheetJobsMaxItems {
		return nil, bad(fmt.Sprintf("单次批量作业最多支持 %d 行，请分批执行", canvasSheetJobsMaxItems))
	}

	itemsInput := req.Items
	runMode := strings.ToLower(strings.TrimSpace(req.RunMode))
	if runMode == "trial" {
		tc := req.TrialCount
		if tc < 1 {
			tc = 3
		}
		if tc < len(itemsInput) {
			itemsInput = itemsInput[:tc]
		}
	}

	conc := req.Concurrency
	if conc <= 0 {
		conc = 3
	} else if conc > canvasSheetJobsMaxConcurrency {
		conc = canvasSheetJobsMaxConcurrency
	}
	effModel := firstStr(strings.TrimSpace(req.ModelRef), strings.TrimSpace(settings.Get().DefaultModel), DefaultSiteImageModelRef)
	effRes := firstStr(strings.ToLower(strings.TrimSpace(req.Resolution)), "1k")

	jobItems := make([]canvasSheetJobItem, 0, len(itemsInput))
	var preflightStyles, preflightLayouts []string
	for i, in := range itemsInput {
		rid := strings.TrimSpace(in.RowID)
		if rid == "" {
			rid = fmt.Sprintf("row_%d", i+1)
		}
		idx := in.RowIndex
		if idx <= 0 {
			idx = i + 1
		}
		itemSpec := in.Item
		if st := strings.TrimSpace(itemSpec.Style); st != "" {
			preflightStyles = append(preflightStyles, st)
		}
		if st2 := strings.TrimSpace(itemSpec.Style2); st2 != "" {
			preflightStyles = append(preflightStyles, st2)
		}
		if ly := strings.TrimSpace(itemSpec.Layout); ly != "" {
			preflightLayouts = append(preflightLayouts, ly)
		}
		cleanFN := jobs.SanitizeCustomFileName(firstStr(strings.TrimSpace(in.FileName), strings.TrimSpace(itemSpec.FileName)))
		if cleanFN != "" {
			itemSpec.FileName = cleanFN
		}
		jobItems = append(jobItems, canvasSheetJobItem{
			RowID:    rid,
			RowIndex: idx,
			Group:    strings.TrimSpace(in.Group),
			FileName: cleanFN,
			Title:    strings.TrimSpace(in.Title),
			Item:     itemSpec,
			Status:   "pending",
		})
	}
	if lockErr := s.preflightLockedResources(r.Context(), preflightStyles, preflightLayouts); lockErr != nil {
		return nil, lockErr
	}

	jobID := "csj_" + newShortID()
	job := &canvasSheetJob{
		canvasSheetJobData: canvasSheetJobData{
			ID:           jobID,
			CanvasDocID:  strings.TrimSpace(req.CanvasDocID),
			ParamsNodeID: strings.TrimSpace(req.ParamsNodeID),
			OutputNodeID: strings.TrimSpace(req.OutputNodeID),
			Title:        firstStr(strings.TrimSpace(req.Title), "画布批量出图"),
			OutputRelDir: strings.TrimSpace(req.OutputRelDir),
			ModelRef:     effModel,
			Resolution:   effRes,
			Concurrency:  conc,
			RunMode:      firstStr(runMode, "all"),
			Status:       "running",
			Items:        jobItems,
		},
		activeImgID: map[string]string{},
	}
	job.pushEventLocked("started", "", 0, fmt.Sprintf("🚀 启动 %d 张批量任务（%d 路并发 · %s）", len(jobItems), conc, strings.ToUpper(effRes)))

	canvasSheetJobsMu.Lock()
	canvasSheetJobs[jobID] = job
	canvasSheetJobsMu.Unlock()

	s.launchCanvasSheetWorkers(job)
	return map[string]any{
		"ok":  true,
		"job": job.snapshot(),
	}, nil
}

// GET /api/canvas/sheet-jobs/{id} (#839)
func (s *Server) canvasSheetJobGet(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	job, err := loadCanvasSheetJob(id)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":  true,
		"job": job.snapshot(),
	}, nil
}

// POST /api/canvas/sheet-jobs/{id}/pause (#839)
func (s *Server) canvasSheetJobPause(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	job, err := loadCanvasSheetJob(id)
	if err != nil {
		return nil, err
	}
	job.mu.Lock()
	if job.Status == "running" {
		job.pauseFlag = true
		job.pushEventLocked("paused", "", 0, "⏸ 已请求暂停：等待当前绘制中的图片收尾…")
	}
	job.mu.Unlock()
	return map[string]any{
		"ok":  true,
		"job": job.snapshot(),
	}, nil
}

// POST /api/canvas/sheet-jobs/{id}/stop (#839)
func (s *Server) canvasSheetJobStop(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	job, err := loadCanvasSheetJob(id)
	if err != nil {
		return nil, err
	}
	job.mu.Lock()
	job.stopFlag = true
	cancelFn := job.cancel
	activeImgs := make([]string, 0, len(job.activeImgID))
	for _, imgID := range job.activeImgID {
		if imgID != "" {
			activeImgs = append(activeImgs, imgID)
		}
	}
	job.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	if s.Jobs != nil {
		for _, imgID := range activeImgs {
			_ = s.Jobs.Cancel(imgID)
		}
	}
	return map[string]any{
		"ok":  true,
		"job": job.snapshot(),
	}, nil
}

// POST /api/canvas/sheet-jobs/{id}/resume (#839)
func (s *Server) canvasSheetJobResume(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	job, err := loadCanvasSheetJob(id)
	if err != nil {
		return nil, err
	}
	var req canvasSheetResumeReq
	_ = decode(r, &req)

	job.mu.Lock()
	if job.Status == "running" && !job.pauseFlag {
		job.mu.Unlock()
		return map[string]any{"ok": true, "job": job.snapshot()}, nil
	}
	if req.Concurrency > 0 {
		c := req.Concurrency
		if c > canvasSheetJobsMaxConcurrency {
			c = canvasSheetJobsMaxConcurrency
		}
		job.Concurrency = c
	}
	if strings.TrimSpace(req.ModelRef) != "" {
		job.ModelRef = strings.TrimSpace(req.ModelRef)
	}
	if strings.TrimSpace(req.Resolution) != "" {
		job.Resolution = strings.ToLower(strings.TrimSpace(req.Resolution))
	}
	onlySet := map[string]bool{}
	for _, rid := range req.RowIDs {
		if t := strings.TrimSpace(rid); t != "" {
			onlySet[t] = true
		}
	}
	var resumeIdxs []int
	var preflightStyles, preflightLayouts []string
	for i := range job.Items {
		st := job.Items[i].Status
		willRun := false
		if len(onlySet) > 0 {
			willRun = onlySet[job.Items[i].RowID]
		} else if st == "running" || st == "pending" || (st == "failed" && req.RetryFailed) {
			willRun = true
		}
		if !willRun {
			continue
		}
		resumeIdxs = append(resumeIdxs, i)
		if v := strings.TrimSpace(job.Items[i].Item.Style); v != "" {
			preflightStyles = append(preflightStyles, v)
		}
		if v := strings.TrimSpace(job.Items[i].Item.Style2); v != "" {
			preflightStyles = append(preflightStyles, v)
		}
		if v := strings.TrimSpace(job.Items[i].Item.Layout); v != "" {
			preflightLayouts = append(preflightLayouts, v)
		}
	}
	if len(resumeIdxs) == 0 {
		job.mu.Unlock()
		return nil, bad("没有待续跑或失败的行")
	}
	job.mu.Unlock()

	if lockErr := s.preflightLockedResources(r.Context(), preflightStyles, preflightLayouts); lockErr != nil {
		return nil, lockErr
	}

	job.mu.Lock()
	if job.Status == "running" && !job.pauseFlag {
		job.mu.Unlock()
		return map[string]any{"ok": true, "job": job.snapshot()}, nil
	}
	pendingCnt := 0
	for _, i := range resumeIdxs {
		if i < 0 || i >= len(job.Items) {
			continue
		}
		job.Items[i].Status = "pending"
		job.Items[i].Error = ""
		job.Items[i].ErrorCode = ""
		job.Items[i].ErrorExtra = nil
		pendingCnt++
	}
	job.LastError = ""
	job.LastErrorCode = ""
	job.LastErrorExtra = nil
	job.pushEventLocked("resumed", "", 0, fmt.Sprintf("▶ 断点续跑：继续生成剩余 %d 张", pendingCnt))
	job.mu.Unlock()

	s.launchCanvasSheetWorkers(job)
	return map[string]any{
		"ok":  true,
		"job": job.snapshot(),
	}, nil
}

func copyExportFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// POST /api/canvas/sheet/export (#839)
// Exports completed/starred sheet images into a structured folder with optional group subdirs + UTF-8 BOM manifest.csv.
func (s *Server) canvasSheetExport(w http.ResponseWriter, r *http.Request) (any, error) {
	var req canvasSheetExportReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Rows) == 0 {
		return nil, bad("没有可导出的行数据")
	}
	st := settings.Get()
	baseWorks := strings.TrimSpace(st.WorksDir)
	if baseWorks == "" {
		baseWorks = appdir.Root()
	}
	projName := sanitizeSheetPathSegment(firstStr(req.Title, "批量出图导出"), 28)
	if projName == "" {
		projName = "批量出图导出"
	}
	stamp := time.Now().Format("20060102-150405")
	exportDir := filepath.Join(filepath.Clean(baseWorks), "工作流", "批量导出", projName+"_"+stamp)
	if err := os.MkdirAll(exportDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建导出目录失败：%w", err)
	}

	rawTpl := strings.TrimSpace(req.NameTemplate)
	nameTpl := rawTpl
	if nameTpl == "" {
		nameTpl = "{index}_{group}_{title}"
	}
	isDefaultTpl := rawTpl == "" || rawTpl == "{index}_{group}_{title}"

	usedNames := map[string]int{}
	exportedCount := 0
	skippedCount := 0
	csvRows := [][]string{{"序号", "分组", "自定义文件名", "状态", "标星", "主题提示词", "画面文案", "导出文件"}}

	for i, row := range req.Rows {
		if req.OnlyStarred && !row.Starred {
			skippedCount++
			continue
		}
		srcPath := strings.TrimSpace(row.ImagePath)
		if srcPath == "" {
			skippedCount++
			continue
		}
		if _, statErr := os.Stat(srcPath); statErr != nil {
			skippedCount++
			continue
		}
		idx := row.RowIndex
		if idx <= 0 {
			idx = i + 1
		}
		ext := strings.ToLower(filepath.Ext(srcPath))
		if ext == "" {
			ext = ".png"
		}
		grpSeg := sanitizeSheetPathSegment(row.Group, 20)
		titleSeg := sanitizeSheetPathSegment(firstStr(row.Title, row.Prompt), 24)
		if titleSeg == "" {
			titleSeg = fmt.Sprintf("item_%03d", idx)
		}
		customSeg := jobs.SanitizeCustomFileName(row.FileName)
		var baseName string
		if customSeg != "" && isDefaultTpl {
			// When a row provides an explicit custom filename and the export template is default,
			// prefer the clean custom filename directly (without _v2 disk redraw suffixes, #850).
			baseName = customSeg
		} else {
			baseName = nameTpl
			baseName = strings.ReplaceAll(baseName, "{filename}", firstStr(customSeg, titleSeg))
			baseName = strings.ReplaceAll(baseName, "{index}", fmt.Sprintf("%03d", idx))
			baseName = strings.ReplaceAll(baseName, "{group}", grpSeg)
			baseName = strings.ReplaceAll(baseName, "{title}", titleSeg)
			baseName = strings.ReplaceAll(baseName, "__", "_")
			baseName = sanitizeSheetPathSegment(baseName, 80)
		}
		if baseName == "" {
			baseName = fmt.Sprintf("%03d_%s", idx, titleSeg)
		}

		relDir := ""
		if req.GroupSubdirs && grpSeg != "" {
			relDir = grpSeg
		}
		key := strings.ToLower(filepath.Join(relDir, baseName+ext))
		if cnt := usedNames[key]; cnt > 0 {
			usedNames[key] = cnt + 1
			baseName = fmt.Sprintf("%s_%d", baseName, cnt+1)
		} else {
			usedNames[key] = 1
		}
		relFile := filepath.Join(relDir, baseName+ext)
		dstPath := filepath.Join(exportDir, relFile)
		if err := copyExportFile(srcPath, dstPath); err != nil {
			skippedCount++
			continue
		}
		exportedCount++
		starTxt := ""
		if row.Starred {
			starTxt = "★"
		}
		csvRows = append(csvRows, []string{
			fmt.Sprintf("%d", idx),
			row.Group,
			customSeg,
			firstStr(row.Status, "done"),
			starTxt,
			row.Prompt,
			row.Text,
			filepath.ToSlash(relFile),
		})
	}

	if exportedCount == 0 {
		_ = os.RemoveAll(exportDir)
		return nil, errors.New("所选范围内没有已生成的本地图片可供导出")
	}

	// Write UTF-8 BOM manifest.csv so Excel opens Chinese cleanly.
	manifestPath := filepath.Join(exportDir, "manifest.csv")
	mf, err := os.Create(manifestPath)
	if err == nil {
		_, _ = mf.Write([]byte{0xEF, 0xBB, 0xBF})
		cw := csv.NewWriter(mf)
		_ = cw.WriteAll(csvRows)
		cw.Flush()
		_ = mf.Close()
	}

	return map[string]any{
		"ok":           true,
		"dir":          exportDir,
		"manifestPath": manifestPath,
		"exported":     exportedCount,
		"skipped":      skippedCount,
	}, nil
}
