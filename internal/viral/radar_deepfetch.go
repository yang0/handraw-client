package viral

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	deepFetchLeaseTTL     = 90 * time.Second
	deepFetchQueueTimeout = 45 * time.Second
)

func isWorkerVersionOlder(cur, min string) bool {
	parse := func(v string) [3]int {
		parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
		var out [3]int
		for i := 0; i < 3 && i < len(parts); i++ {
			n, _ := strconv.Atoi(parts[i])
			out[i] = n
		}
		return out
	}
	a, b := parse(cur), parse(min)
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// IsJunkViralComment reports whether a scraped comment body is empty or UI placeholder noise
// such as "...", "···", "⋯", or standalone punctuation (#586).
func IsJunkViralComment(raw string) bool {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '\u200B', '\u200C', '\u200D', '\uFEFF', '\u2060':
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return true
	}
	for _, r := range cleaned {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return false
		}
	}
	return true
}

// SanitizeRadarComments removes empty/placeholder-only comments while preserving order and deduping (#586).
func SanitizeRadarComments(in []RadarComment) []RadarComment {
	if len(in) == 0 {
		return nil
	}
	out := make([]RadarComment, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, cm := range in {
		body := trimRuneLen(strings.TrimSpace(cm.Content), 500)
		if IsJunkViralComment(body) {
			continue
		}
		key := strings.ToLower(body)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, RadarComment{
			Author:  trimRuneLen(strings.TrimSpace(cm.Author), 40),
			Content: body,
			Likes:   max(0, cm.Likes),
			Time:    strings.TrimSpace(cm.Time),
		})
		if len(out) >= 30 {
			break
		}
	}
	return out
}

// DeepFetchEngineForPlatform decides whether single-post full-content deep fetch
// runs directly in Go or on the Chrome extension's isolated deep-fetch worker (#518, #577).
func DeepFetchEngineForPlatform(platform string) string {
	switch NormalizePlatform(platform) {
	case PlatformWechatArticle, PlatformWechatGallery, PlatformWechatChannels, PlatformBilibili, PlatformRSS, PlatformWeb:
		return RadarEngineDirect
	default:
		// Xiaohongshu, Douyin, X, and YouTube watch-pages run in Chrome extension
		// to use logged-in browser context and avoid HTTP 429 / anti-bot gates.
		return RadarEngineExtension
	}
}

func (s *RadarService) saveDeepFetchJob(job *DeepFetchJob) error {
	if s.db == nil || job == nil {
		return nil
	}
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.Marshal(job)
	if err != nil {
		return err
	}
	return s.db.PutDoc(&store.Doc{
		Kind:      docKindRadarDeepFetchJob,
		ID:        job.ID,
		Name:      job.Title,
		Data:      raw,
		CreatedAt: firstNonEmptyStr(job.CreatedAt, job.UpdatedAt),
		UpdatedAt: job.UpdatedAt,
	})
}

// GetDeepFetchJob loads one DeepFetchJob by ID.
func (s *RadarService) GetDeepFetchJob(id string) (*DeepFetchJob, error) {
	if s.db == nil {
		return nil, fmt.Errorf("数据库未初始化")
	}
	doc, err := s.db.GetDoc(docKindRadarDeepFetchJob, strings.TrimSpace(id))
	if err != nil {
		return nil, fmt.Errorf("未找到全量深抓任务")
	}
	var job DeepFetchJob
	if err := json.Unmarshal(doc.Data, &job); err != nil {
		return nil, err
	}
	return &job, nil
}

// ListDeepFetchJobs returns recent single-post deep-fetch jobs sorted newest-first (capped to 30).
func (s *RadarService) ListDeepFetchJobs() []DeepFetchJob {
	if s.db == nil {
		return []DeepFetchJob{}
	}
	docs, err := s.db.ListDocs(docKindRadarDeepFetchJob, false)
	if err != nil {
		return []DeepFetchJob{}
	}
	out := make([]DeepFetchJob, 0, len(docs))
	for _, d := range docs {
		var j DeepFetchJob
		if json.Unmarshal(d.Data, &j) == nil && j.ID != "" {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt > out[j].CreatedAt
	})
	if len(out) > 30 {
		for _, old := range out[30:] {
			if old.Status != DeepFetchStatusQueued && old.Status != DeepFetchStatusRunning {
				_ = s.db.DeleteDocHard(docKindRadarDeepFetchJob, old.ID)
			}
		}
		out = out[:30]
	}
	return out
}

// StartDeepFetch enqueues an on-demand single-post full-content fetch job on the isolated lane.
// Completely independent from radar scheduling, queues, and leases (#518).
func (s *RadarService) StartDeepFetch(postID string, force bool) (*DeepFetchJob, *RadarPost, error) {
	post, err := s.GetPost(strings.TrimSpace(postID))
	if err != nil {
		return nil, nil, err
	}
	post.SourceURL = SanitizeHTTPURL(post.SourceURL)
	if post.SourceURL == "" {
		if post.Platform == PlatformWechatChannels {
			return nil, nil, fmt.Errorf("该视频号作品暂无公开分享链接，请点击「☁ 云端获取详情」获取视频与最新数据")
		}
		return nil, nil, fmt.Errorf("该条动态缺少有效原文链接，无法深抓")
	}
	if post.Platform == PlatformWechatChannels && !isFreeWechatChannelsShareURL(post.SourceURL) {
		return nil, nil, fmt.Errorf("该视频号链接不支持免登录直连，请点击「☁ 云端获取详情」获取视频与最新数据")
	}
	if post.Platform == PlatformXiaohongshu && post.AccountID == RankFeedAccountID && !strings.Contains(strings.ToLower(post.SourceURL), "xsec_token=") {
		return nil, nil, fmt.Errorf("该小红书榜单/搜索链接缺少 xsec_token 授权参数，无法后台直接抓取；请点击「搜原贴 ↗」在浏览器打开后使用 Chrome 灵感捕手一键剪藏")
	}

	// Already deep-fetched and user did not ask to force-refresh -> avoid redundant scraping,
	// while still ensuring it is archived into "我的爆款库" if not saved yet.
	// Auto-heal older cached WeChat posts poisoned by UI chrome fallback (#559).
	if !force && post.FullFetchedAt != "" && !isWechatShellChromeNoise(post.FullText) && (strings.TrimSpace(post.FullText) != "" || len(post.MediaURLs) > 1 || len(post.TopComments) > 0) {
		healedVideo := false
		if post.Platform == PlatformXArticle && strings.TrimSpace(post.VideoURL) == "" {
			eCtx, eCancel := context.WithTimeout(context.Background(), 10*time.Second)
			healedVideo = enrichXPostVideoViaFxTwitter(eCtx, s.httpClient, post)
			eCancel()
			if healedVideo {
				_ = s.savePost(post)
			}
		}
		if post.SavedViralID == "" || healedVideo {
			s.deepFetchMu.Lock()
			hook := s.onDeepFetchDone
			s.deepFetchMu.Unlock()
			if hook != nil {
				if vid := strings.TrimSpace(hook(post)); vid != "" {
					post.SavedViralID = vid
					post.IsRead = true
					_ = s.savePost(post)
				}
			}
		}
		nowStr := time.Now().UTC().Format(time.RFC3339)
		cachedMsg := "该条爆款已完成全量深抓并收入「我的爆款库」"
		if healedVideo {
			cachedMsg = "已补充抓回 X 视频直链并同步更新「我的爆款库」"
		}
		return &DeepFetchJob{
			ID:         "df_cached_" + post.ID,
			PostID:     post.ID,
			AccountID:  post.AccountID,
			Platform:   post.Platform,
			Engine:     DeepFetchEngineForPlatform(post.Platform),
			Title:      post.Title,
			SourceURL:  post.SourceURL,
			Status:     DeepFetchStatusDone,
			Progress:   100,
			Stage:      "done",
			Message:    cachedMsg,
			FinishedAt: post.FullFetchedAt,
			CreatedAt:  nowStr,
			UpdatedAt:  nowStr,
		}, post, nil
	}

	// Return existing active job idempotently if already queued/running.
	for _, existing := range s.ListDeepFetchJobs() {
		if existing.PostID == post.ID && (existing.Status == DeepFetchStatusQueued || existing.Status == DeepFetchStatusRunning) {
			copyJob := existing
			return &copyJob, post, nil
		}
	}

	engine := DeepFetchEngineForPlatform(post.Platform)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	queueMsg := "已加入独立深抓队列，准备开始…"
	if engine == RadarEngineExtension {
		if s.IsPlatformRiskControlPaused(post.Platform) {
			queueMsg = "当前平台处于风控熔断冷静期，暂缓派发深抓任务；请先在 Chrome 正常浏览过一次验证后再恢复巡检"
		} else {
			curWorkerVer := strings.TrimSpace(s.Stats().WorkerVersion)
			s.deepFetchMu.Lock()
			dfOnline := !s.deepFetchWorkerLastSeen.IsZero() && time.Since(s.deepFetchWorkerLastSeen) <= 2*time.Minute
			s.deepFetchMu.Unlock()
			if dfOnline {
				queueMsg = "已派发至 Chrome 独立深抓队列，等待接单…"
				if post.Platform == PlatformYouTube && curWorkerVer != "" && isWorkerVersionOlder(curWorkerVer, "1.3.14") {
					queueMsg = "检测到 Chrome 灵感捕手版本较旧（" + curWorkerVer + "），请在 chrome://extensions 点刷新升级至 v1.3.14 以完整抓取油管视频帧、字幕与热评"
				} else if post.Platform == PlatformDouyin && curWorkerVer != "" && isWorkerVersionOlder(curWorkerVer, "1.3.16") {
					queueMsg = "检测到 Chrome 灵感捕手版本较旧（" + curWorkerVer + "），请在 chrome://extensions 点刷新升级至 v1.3.16+ 以完整抓取抖音热门评论"
				}
			} else {
				queueMsg = "等待 Chrome 灵感捕手扩展接单（请确认 Chrome 已打开且「手绘风灵感捕手」已升级至 v1.3.14）"
			}
		}
	}
	job := &DeepFetchJob{
		ID:        "df_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
		PostID:    post.ID,
		AccountID: post.AccountID,
		Platform:  post.Platform,
		Engine:    engine,
		Title:     firstNonEmptyStr(post.Title, "未命名爆款"),
		SourceURL: post.SourceURL,
		Status:    DeepFetchStatusQueued,
		Progress:  8,
		Stage:     "queued",
		Message:   queueMsg,
		CreatedAt: nowStr,
		UpdatedAt: nowStr,
	}
	if err := s.saveDeepFetchJob(job); err != nil {
		return nil, nil, err
	}

	if engine == RadarEngineDirect {
		go s.runDirectDeepFetchJob(job.ID)
	} else {
		s.deepFetchMu.Lock()
		s.deepFetchQueue = append(s.deepFetchQueue, job.ID)
		s.deepFetchMu.Unlock()
	}

	s.emit("viral_deepfetch", map[string]any{
		"action": "started",
		"job":    job,
	})
	return job, post, nil
}

// SetPostVideoURL attaches a locally cached video file path to a radar post (#581).
func (s *RadarService) SetPostVideoURL(postID, videoURL string) (*RadarPost, error) {
	post, err := s.GetPost(strings.TrimSpace(postID))
	if err != nil {
		return nil, err
	}
	post.VideoURL = strings.TrimSpace(videoURL)
	if post.VideoURL != "" {
		post.ContentType = ContentVideo
	}
	if err := s.savePost(post); err != nil {
		return nil, err
	}
	return post, nil
}

// CancelDeepFetchJob cancels a queued or running single-post deep-fetch job.
func (s *RadarService) CancelDeepFetchJob(jobID string) (*DeepFetchJob, error) {
	job, err := s.GetDeepFetchJob(jobID)
	if err != nil {
		return nil, err
	}
	if job.Status == DeepFetchStatusDone || job.Status == DeepFetchStatusError || job.Status == DeepFetchStatusCanceled {
		return job, nil
	}

	s.deepFetchMu.Lock()
	if cancel, ok := s.deepFetchCancels[job.ID]; ok {
		cancel()
		delete(s.deepFetchCancels, job.ID)
	}
	delete(s.deepFetchLeases, job.ID)
	nextQ := s.deepFetchQueue[:0]
	for _, qid := range s.deepFetchQueue {
		if qid != job.ID {
			nextQ = append(nextQ, qid)
		}
	}
	s.deepFetchQueue = nextQ
	s.deepFetchMu.Unlock()

	job.Status = DeepFetchStatusCanceled
	job.Message = "已取消单条全量深抓"
	job.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	_ = s.saveDeepFetchJob(job)

	s.emit("viral_deepfetch", map[string]any{
		"action": "canceled",
		"job":    job,
	})
	return job, nil
}

// NextDeepFetchWorkerTask leases at most ONE single-post deep-fetch job strictly on the isolated lane.
// Never inspects, touches, or blocks the radar lane's leases/queues (#518).
func (s *RadarService) NextDeepFetchWorkerTask(workerVersion string, skipPlatforms ...string) *DeepFetchWorkerTask {
	skip := map[string]bool{}
	for _, sp := range skipPlatforms {
		for _, tok := range strings.Split(sp, ",") {
			if t := strings.TrimSpace(tok); t != "" {
				skip[NormalizePlatform(t)] = true
			}
		}
	}
	now := time.Now().UTC()

	s.deepFetchMu.Lock()
	s.deepFetchWorkerLastSeen = now
	for id, exp := range s.deepFetchLeases {
		if now.After(exp) {
			delete(s.deepFetchLeases, id)
		}
	}
	if len(s.deepFetchLeases) > 0 {
		s.deepFetchMu.Unlock()
		return nil
	}
	qCopy := append([]string(nil), s.deepFetchQueue...)
	s.deepFetchMu.Unlock()

	jobs := s.ListDeepFetchJobs()
	byID := map[string]DeepFetchJob{}
	for _, j := range jobs {
		byID[j.ID] = j
	}

	s.mu.Lock()
	guardRec := s.loadGuard()
	s.mu.Unlock()

	var chosenJob *DeepFetchJob
	for _, jid := range qCopy {
		if j, ok := byID[jid]; ok && j.Engine == RadarEngineExtension && j.Status == DeepFetchStatusQueued && !skip[j.Platform] && !isPlatformRiskControlPaused(guardRec, j.Platform, now) {
			copyJ := j
			chosenJob = &copyJ
			break
		}
	}
	if chosenJob == nil {
		for i := len(jobs) - 1; i >= 0; i-- {
			j := jobs[i]
			if j.Engine == RadarEngineExtension && j.Status == DeepFetchStatusQueued && !skip[j.Platform] && !isPlatformRiskControlPaused(guardRec, j.Platform, now) {
				copyJ := j
				chosenJob = &copyJ
				break
			}
		}
	}
	if chosenJob == nil {
		return nil
	}

	s.deepFetchMu.Lock()
	if len(s.deepFetchLeases) > 0 {
		s.deepFetchMu.Unlock()
		return nil
	}
	s.deepFetchLeases[chosenJob.ID] = now.Add(deepFetchLeaseTTL)
	nextQ := s.deepFetchQueue[:0]
	for _, qid := range s.deepFetchQueue {
		if qid != chosenJob.ID {
			nextQ = append(nextQ, qid)
		}
	}
	s.deepFetchQueue = nextQ
	s.deepFetchMu.Unlock()

	chosenJob.Status = DeepFetchStatusRunning
	chosenJob.Progress = 18
	chosenJob.Stage = "opening"
	chosenJob.StartedAt = now.Format(time.RFC3339)
	chosenJob.Message = "Chrome 已接单，正在后台打开原帖页面…"
	_ = s.saveDeepFetchJob(chosenJob)

	s.emit("viral_deepfetch", map[string]any{
		"action": "running",
		"job":    chosenJob,
	})

	accProfileURL := ""
	if chosenJob.AccountID != "" {
		if acc, err := s.GetAccount(chosenJob.AccountID); err == nil && acc != nil {
			accProfileURL = strings.TrimSpace(acc.ProfileURL)
		}
	}

	return &DeepFetchWorkerTask{
		JobID:             chosenJob.ID,
		PostID:            chosenJob.PostID,
		Platform:          chosenJob.Platform,
		SourceURL:         chosenJob.SourceURL,
		AccountProfileURL: accProfileURL,
		Title:             chosenJob.Title,
	}
}

// RecoverStaleDeepFetchJobs fails queued/running deep-fetch jobs that timed out without worker pickup
// or progress so the UI always receives explicit, actionable feedback instead of hanging at 8% (#519).
func (s *RadarService) RecoverStaleDeepFetchJobs(forceRunning bool) {
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	s.deepFetchMu.Lock()
	activeDirect := make(map[string]bool, len(s.deepFetchCancels))
	for id := range s.deepFetchCancels {
		activeDirect[id] = true
	}
	for id, exp := range s.deepFetchLeases {
		if now.After(exp) {
			delete(s.deepFetchLeases, id)
		}
	}
	activeLeases := make(map[string]bool, len(s.deepFetchLeases))
	for id := range s.deepFetchLeases {
		activeLeases[id] = true
	}
	s.deepFetchMu.Unlock()

	for _, job := range s.ListDeepFetchJobs() {
		if job.Status != DeepFetchStatusQueued && job.Status != DeepFetchStatusRunning {
			continue
		}
		if job.Engine == RadarEngineDirect && activeDirect[job.ID] {
			continue
		}
		refTime := parseAnyRFC3339(firstNonEmptyStr(job.UpdatedAt, job.StartedAt, job.CreatedAt))
		if refTime.IsZero() {
			continue
		}
		age := now.Sub(refTime)

		errMsg := ""
		if job.Status == DeepFetchStatusQueued && job.Engine == RadarEngineExtension && age >= deepFetchQueueTimeout {
			errMsg = "等待 Chrome 扩展接单超时（45秒无响应）：请确认 Chrome 已打开、且「手绘风灵感捕手」扩展已刷新至 v1.3.14 并完成配对"
		} else if job.Status == DeepFetchStatusRunning && !activeLeases[job.ID] && (forceRunning || age >= deepFetchLeaseTTL) {
			errMsg = "深抓执行超时（超过 90 秒无进展）：可能页面卡死、扩展被休眠或触发平台限制，请重试或在浏览器打开原帖"
		}
		if errMsg == "" {
			continue
		}

		s.deepFetchMu.Lock()
		delete(s.deepFetchLeases, job.ID)
		nextQ := s.deepFetchQueue[:0]
		for _, qid := range s.deepFetchQueue {
			if qid != job.ID {
				nextQ = append(nextQ, qid)
			}
		}
		s.deepFetchQueue = nextQ
		s.deepFetchMu.Unlock()

		job.Status = DeepFetchStatusError
		job.Error = errMsg
		job.Message = errMsg
		job.FinishedAt = nowStr
		_ = s.saveDeepFetchJob(&job)
		s.emit("viral_deepfetch", map[string]any{
			"action": "error",
			"job":    &job,
		})
	}
}

// ReportDeepFetchProgress updates intermediate stage & percentage progress for an active deep-fetch job (#519).
// Returns canceled=true if the user already canceled the job so the worker can stop cleanly.
func (s *RadarService) ReportDeepFetchProgress(prog DeepFetchWorkerProgress) (bool, error) {
	job, err := s.GetDeepFetchJob(prog.JobID)
	if err != nil {
		return false, err
	}
	if job.Status == DeepFetchStatusCanceled {
		return true, nil
	}
	if job.Status == DeepFetchStatusDone || job.Status == DeepFetchStatusError {
		return false, nil
	}

	now := time.Now().UTC()
	s.deepFetchMu.Lock()
	if job.Engine == RadarEngineExtension {
		s.deepFetchLeases[job.ID] = now.Add(deepFetchLeaseTTL)
		s.deepFetchWorkerLastSeen = now
	}
	s.deepFetchMu.Unlock()

	pct := prog.Progress
	if pct < 0 {
		pct = 0
	}
	if pct > 99 {
		pct = 99
	}
	if pct > job.Progress {
		job.Progress = pct
	}
	if st := strings.TrimSpace(prog.Stage); st != "" {
		job.Stage = st
	}
	if msg := strings.TrimSpace(prog.Message); msg != "" {
		job.Message = trimRuneLen(msg, 160)
	}
	if job.Status == DeepFetchStatusQueued {
		job.Status = DeepFetchStatusRunning
		if job.StartedAt == "" {
			job.StartedAt = now.Format(time.RFC3339)
		}
	}
	_ = s.saveDeepFetchJob(job)
	s.emit("viral_deepfetch", map[string]any{
		"action": "progress",
		"job":    job,
	})
	return false, nil
}

// ReportDeepFetchWorkerResult persists the single post's full body, gallery images, tags,
// and hot comments, completely isolated from radar account scheduling/cooldowns (#518).
func (s *RadarService) ReportDeepFetchWorkerResult(rep DeepFetchWorkerReport) (*RadarPost, error) {
	s.deepFetchMu.Lock()
	delete(s.deepFetchLeases, rep.JobID)
	s.deepFetchWorkerLastSeen = time.Now().UTC()
	s.deepFetchMu.Unlock()

	job, err := s.GetDeepFetchJob(rep.JobID)
	if err != nil {
		return nil, err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)

	if job.Status == DeepFetchStatusCanceled || strings.EqualFold(rep.Status, DeepFetchStatusCanceled) {
		job.Status = DeepFetchStatusCanceled
		job.FinishedAt = nowStr
		_ = s.saveDeepFetchJob(job)
		s.emit("viral_deepfetch", map[string]any{"action": "canceled", "job": job})
		return nil, nil
	}

	status := classifyWorkerReportStatus(rep.Status, rep.Error)
	if status == RadarStatusNeedsLogin || status == RadarStatusError || status == RadarStatusRiskControl || status == RadarStatusTransient {
		// Resilience fallback for X/Twitter (#842): when the Chrome background tab times out
		// (e.g. "X 推文详情页超时未渲染"), recover public tweet text/media/MP4 directly via
		// FxTwitter -> VxTwitter -> d.fxtwitter.com instead of failing the user's deep-fetch.
		recoveredX := false
		if (status == RadarStatusError || status == RadarStatusTransient) && job.Platform == PlatformXArticle {
			if p, pErr := s.GetPost(job.PostID); pErr == nil && p != nil && strings.TrimSpace(p.SourceURL) != "" {
				eCtx, eCancel := context.WithTimeout(context.Background(), 15*time.Second)
				meta, mErr := resolveXPostMetaWithHooks(eCtx, s.httpClient, p.SourceURL)
				eCancel()
				if mErr == nil && (meta.VideoURL != "" || meta.FullText != "" || len(meta.MediaURLs) > 0) {
					rep.Status = RadarStatusOK
					rep.Error = ""
					if strings.TrimSpace(rep.FullText) == "" && meta.FullText != "" {
						rep.FullText = meta.FullText
					}
					if strings.TrimSpace(rep.Title) == "" && meta.Title != "" {
						rep.Title = meta.Title
					}
					if strings.TrimSpace(rep.AuthorName) == "" && meta.AuthorName != "" {
						rep.AuthorName = meta.AuthorName
					}
					if strings.TrimSpace(rep.AuthorAvatar) == "" && meta.AuthorAvatar != "" {
						rep.AuthorAvatar = meta.AuthorAvatar
					}
					if strings.TrimSpace(rep.CoverURL) == "" && meta.ThumbnailURL != "" {
						rep.CoverURL = meta.ThumbnailURL
					}
					if strings.TrimSpace(rep.VideoURL) == "" && meta.VideoURL != "" {
						rep.VideoURL = meta.VideoURL
					}
					if len(rep.MediaURLs) == 0 && len(meta.MediaURLs) > 0 {
						rep.MediaURLs = meta.MediaURLs
					}
					if strings.TrimSpace(rep.PublishedAt) == "" && meta.PublishedAt != "" {
						rep.PublishedAt = meta.PublishedAt
					}
					if rep.Metrics == nil && meta.Metrics != nil {
						rep.Metrics = meta.Metrics
					}
					if meta.VideoURL != "" {
						rep.ContentType = ContentVideo
					}
					status = RadarStatusOK
					recoveredX = true
				}
			}
		}
		if !recoveredX {
			if status == RadarStatusRiskControl {
				s.tripPlatformRiskControl(job.Platform, trimRuneLen(strings.TrimSpace(rep.Error), 240), time.Now().UTC())
			}
			job.Status = DeepFetchStatusError
			job.Error = trimRuneLen(strings.TrimSpace(rep.Error), 240)
			fallbackMsg := "单条全量深抓失败"
			switch status {
			case RadarStatusRiskControl:
				fallbackMsg = "触发安全验证或限流，已自动暂停该平台后台抓取"
			case RadarStatusTransient:
				fallbackMsg = "页面暂未就绪或加载超时，可稍后重试"
			case RadarStatusNeedsLogin:
				fallbackMsg = "当前页面为未登录或游客态，请在浏览器登录后重试"
			}
			job.Message = firstNonEmptyStr(strings.TrimSpace(rep.Message), job.Error, fallbackMsg)
			job.FinishedAt = nowStr
			_ = s.saveDeepFetchJob(job)
			s.emit("viral_deepfetch", map[string]any{"action": "error", "job": job})
			return nil, nil
		}
	}

	post, err := s.GetPost(job.PostID)
	if err != nil {
		job.Status = DeepFetchStatusError
		job.Error = "对应动态已不存在"
		job.FinishedAt = nowStr
		_ = s.saveDeepFetchJob(job)
		return nil, err
	}

	if su := strings.TrimSpace(rep.SourceURL); su != "" {
		if preserved := PreserveAccessURL(post.Platform, su); preserved != "" {
			post.SourceURL = preserved
		}
	}
	if t := strings.TrimSpace(rep.Title); t != "" && (post.Title == "" || strings.HasPrefix(post.Title, "未命名") || strings.HasPrefix(post.Title, "正在抓取") || strings.Contains(post.Title, "作品 ")) {
		post.Title = trimRuneLen(t, 180)
	}
	if an := strings.TrimSpace(rep.AuthorName); an != "" && (post.AuthorName == "" || post.AccountID == ManualIngestAccountID) {
		post.AuthorName = trimRuneLen(an, 80)
	}
	if aa := normalizeHTTPURL(rep.AuthorAvatar); aa != "" && post.AuthorAvatar == "" {
		post.AuthorAvatar = aa
	}
	if ft := strings.TrimSpace(rep.FullText); ft != "" {
		post.FullText = trimRuneLen(ft, 32000)
		if post.Summary == "" {
			post.Summary = trimRuneLen(ft, 360)
		}
	} else if rep.ContentType == ContentGallery && len(rep.MediaURLs) > 0 && strings.Contains(post.FullText, "![图") {
		post.FullText = stripRawWechatGalleryImageMarkdown(post.FullText)
	}
	if sum := strings.TrimSpace(rep.Summary); sum != "" && (post.Summary == "" || job.Progress >= 50) {
		post.Summary = trimRuneLen(sum, 360)
	}
	if pub := strings.TrimSpace(rep.PublishedAt); pub != "" && (post.PublishedAt == "" || post.PublishedAt == post.FetchedAt) {
		post.PublishedAt = pub
	}
	if cov := normalizeHTTPURL(rep.CoverURL); cov != "" && !IsNonImageWechatMediaURL(cov) {
		post.CoverURL = cov
	}
	if vu := normalizeHTTPURL(rep.VideoURL); vu != "" {
		post.VideoURL = vu
	} else if lp := strings.TrimSpace(rep.VideoURL); lp != "" && filepath.IsAbs(lp) {
		if st, err := os.Stat(lp); err == nil && !st.IsDir() && st.Size() > 0 {
			post.VideoURL = lp
		}
	}
	if ct := strings.TrimSpace(rep.ContentType); ct != "" {
		post.ContentType = InferContentType(post.Platform, ct)
	}

	// Merge all gallery media URLs (up to 24 high-res images), deduplicating CDN signed/resize variants.
	isWechatPlat := post.Platform == PlatformWechatArticle || post.Platform == PlatformWechatGallery
	if len(rep.MediaURLs) > 0 {
		seenImg := map[string]bool{}
		mergedMedia := make([]string, 0, len(rep.MediaURLs)+len(post.MediaURLs))
		addImg := func(raw string) {
			if len(mergedMedia) >= 24 {
				return
			}
			u := normalizeHTTPURL(raw)
			if u == "" {
				lp := strings.TrimSpace(raw)
				if lp != "" && filepath.IsAbs(lp) {
					if st, err := os.Stat(lp); err == nil && !st.IsDir() && st.Size() > 0 {
						u = lp
					}
				}
			}
			if u == "" {
				return
			}
			if isWechatPlat && (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) && IsNonImageWechatMediaURL(u) {
				return
			}
			key := u
			if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
				key = mediaAssetDedupKey(u)
			}
			if seenImg[key] {
				return
			}
			seenImg[key] = true
			mergedMedia = append(mergedMedia, u)
		}
		for _, u := range rep.MediaURLs {
			addImg(u)
		}
		for _, u := range post.MediaURLs {
			addImg(u)
		}
		if len(mergedMedia) > 0 {
			post.MediaURLs = mergedMedia
			// Keep CoverURL aligned with fresh deep-fetched lead image if empty, same CDN asset,
			// or a WeChat post whose og:image / legacy cover mismatched or expired (#918).
			if post.CoverURL == "" ||
				mediaAssetDedupKey(post.CoverURL) == mediaAssetDedupKey(mergedMedia[0]) ||
				(isWechatPlat && (post.ContentType == ContentGallery || strings.TrimSpace(rep.CoverURL) == "" || IsNonImageWechatMediaURL(post.CoverURL))) {
				post.CoverURL = mergedMedia[0]
			}
			if post.Metrics.ImageCount < len(mergedMedia) {
				post.Metrics.ImageCount = len(mergedMedia)
			}
		}
	}

	// Merge tags (deduped, max 20).
	if len(rep.Tags) > 0 {
		seenTag := map[string]bool{}
		tags := make([]string, 0, len(rep.Tags))
		for _, tg := range rep.Tags {
			c := strings.TrimSpace(strings.TrimLeft(tg, "#"))
			if c == "" || seenTag[strings.ToLower(c)] || len(tags) >= 20 {
				continue
			}
			seenTag[strings.ToLower(c)] = true
			tags = append(tags, trimRuneLen(c, 32))
		}
		if len(tags) > 0 {
			post.Tags = tags
		}
	}

	// Merge top comments (deduped, max 20), purging legacy ellipsis/placeholder noise (#586).
	if len(rep.TopComments) > 0 {
		seenC := map[string]bool{}
		comments := make([]RadarComment, 0, len(rep.TopComments))
		for _, cm := range rep.TopComments {
			body := trimRuneLen(strings.TrimSpace(cm.Content), 500)
			if IsJunkViralComment(body) || seenC[body] || len(comments) >= 20 {
				continue
			}
			seenC[body] = true
			comments = append(comments, RadarComment{
				Author:  trimRuneLen(strings.TrimSpace(cm.Author), 40),
				Content: body,
				Likes:   cm.Likes,
				Time:    strings.TrimSpace(cm.Time),
			})
		}
		if len(comments) > 0 {
			post.TopComments = comments
		} else {
			post.TopComments = SanitizeRadarComments(post.TopComments)
		}
	} else {
		post.TopComments = SanitizeRadarComments(post.TopComments)
	}

	if rep.Metrics != nil {
		post.Metrics = mergeRadarMetrics(post.Metrics, *rep.Metrics)
	}
	// X web player uses MSE blob: URLs so DOM scraping cannot read MP4 streams directly;
	// enrich missing X videoUrl/duration/thumbnail via FxTwitter (with VxTwitter fallback) (#578).
	if post.Platform == PlatformXArticle && strings.TrimSpace(post.VideoURL) == "" {
		eCtx, eCancel := context.WithTimeout(context.Background(), 10*time.Second)
		enrichXPostVideoViaFxTwitter(eCtx, s.httpClient, post)
		eCancel()
	}

	post.FullFetchedAt = nowStr
	if err := s.savePost(post); err != nil {
		return nil, err
	}

	// Automatically archive every deep-fetched post into "我的爆款库" (Viral Vault) (#518).
	autoSavedToVault := false
	s.deepFetchMu.Lock()
	doneHook := s.onDeepFetchDone
	s.deepFetchMu.Unlock()
	if doneHook != nil {
		if vid := strings.TrimSpace(doneHook(post)); vid != "" {
			post.SavedViralID = vid
			post.IsRead = true
			_ = s.savePost(post)
			autoSavedToVault = true
		}
	}

	parts := []string{}
	if n := len([]rune(post.FullText)); n > 0 {
		parts = append(parts, fmt.Sprintf("正文 %d 字", n))
	}
	if len(post.MediaURLs) > 0 {
		parts = append(parts, fmt.Sprintf("%d 张配图", len(post.MediaURLs)))
	}
	if post.VideoURL != "" {
		parts = append(parts, "🎬 可播视频")
	}
	if len(post.TopComments) > 0 {
		parts = append(parts, fmt.Sprintf("%d 条热评", len(post.TopComments)))
	}
	summaryMsg := "已完成全量深抓"
	if len(parts) > 0 {
		summaryMsg = "已抓取：" + strings.Join(parts, " · ")
	}
	if autoSavedToVault {
		summaryMsg += " · 已自动收入「我的爆款库」"
	}

	job.Status = DeepFetchStatusDone
	job.Progress = 100
	job.Stage = "done"
	job.Error = ""
	job.Message = firstNonEmptyStr(strings.TrimSpace(rep.Message), summaryMsg)
	job.FinishedAt = nowStr
	_ = s.saveDeepFetchJob(job)

	s.emit("viral_deepfetch", map[string]any{
		"action": "done",
		"job":    job,
		"post":   post,
	})
	return post, nil
}

func (s *RadarService) runDirectDeepFetchJob(jobID string) {
	job, err := s.GetDeepFetchJob(jobID)
	if err != nil {
		return
	}
	post, err := s.GetPost(job.PostID)
	if err != nil {
		job.Status = DeepFetchStatusError
		job.Error = "对应动态已不存在"
		job.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		_ = s.saveDeepFetchJob(job)
		s.emit("viral_deepfetch", map[string]any{"action": "error", "job": job})
		return
	}

	directTimeout := 40 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), directTimeout)
	s.deepFetchMu.Lock()
	s.deepFetchCancels[job.ID] = cancel
	s.deepFetchMu.Unlock()
	defer func() {
		cancel()
		s.deepFetchMu.Lock()
		delete(s.deepFetchCancels, job.ID)
		s.deepFetchMu.Unlock()
	}()

	job.Status = DeepFetchStatusRunning
	job.Progress = 15
	job.Stage = "fetching"
	job.StartedAt = time.Now().UTC().Format(time.RFC3339)
	job.Message = "正在连接目标页面…"
	_ = s.saveDeepFetchJob(job)
	s.emit("viral_deepfetch", map[string]any{"action": "running", "job": job})

	onProgress := func(pct int, stage, msg string) {
		if ctx.Err() != nil {
			return
		}
		_, _ = s.ReportDeepFetchProgress(DeepFetchWorkerProgress{
			JobID:    job.ID,
			PostID:   post.ID,
			Progress: pct,
			Stage:    stage,
			Message:  msg,
		})
	}

	rep := DeepFetchWorkerReport{
		JobID:  job.ID,
		PostID: post.ID,
	}
	var fetchErr error
	switch post.Platform {
	case PlatformWechatArticle, PlatformWechatGallery:
		fetchErr = fetchWechatPostDeepDirect(ctx, s.directHTTP, post.SourceURL, &rep, onProgress)
	case PlatformWechatChannels:
		fetchErr = fetchWechatChannelsPostDeepDirect(ctx, s.directHTTP, post.SourceURL, &rep, onProgress)
	case PlatformBilibili:
		fetchErr = fetchBilibiliPostDeepDirect(ctx, s.directHTTP, post, &rep, onProgress)
	case PlatformYouTube:
		fetchErr = fetchYouTubePostDeepDirect(ctx, s.httpClient, post, &rep, onProgress)
	default:
		fetchErr = fetchWebArticleDeepDirect(ctx, s.httpClient, s.directHTTP, post.SourceURL, &rep, onProgress)
	}

	if ctx.Err() == context.Canceled {
		rep.Status = DeepFetchStatusCanceled
	} else if fetchErr != nil {
		rep.Status = RadarStatusError
		rep.Error = fetchErr.Error()
	} else {
		onProgress(92, "saving", "解析完成，正在写入本地爆款雷达库…")
		rep.Status = RadarStatusOK
	}
	_, _ = s.ReportDeepFetchWorkerResult(rep)
}

// ==================== GO DIRECT SINGLE-POST DEEP FETCHERS ====================

var (
	dfScriptStyleRe = regexp.MustCompile(`(?is)<(?:script|style|noscript|svg)[^>]*>.*?</(?:script|style|noscript|svg)>`)
	dfBlockTagRe    = regexp.MustCompile(`(?i)</?(?:p|div|section|br|li|h[1-6]|blockquote|tr|article)[^>]*>`)
	dfAnyTagRe      = regexp.MustCompile(`(?s)<[^>]+>`)
	dfImgSrcRe      = regexp.MustCompile(`(?i)<img[^>]+(?:data-src|src)=["'](https?://[^"']+|//[^"']+)["']`)
	dfWxContentRe   = regexp.MustCompile(`(?is)<div[^>]+id=["']js_content["'][^>]*>(.*?)</div>\s*<script`)
	dfWxTitleRe     = regexp.MustCompile(`(?is)<h1[^>]+id=["']activity-name["'][^>]*>(.*?)</h1>`)
	dfOGTitleRe     = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:title["'][^>]+content=["']([^"']+)["']`)
	dfOGImageRe     = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:image["'][^>]+content=["']([^"']+)["']`)
	dfArticleRe     = regexp.MustCompile(`(?is)<(?:article|main)[^>]*>(.*?)</(?:article|main)>`)
	dfBodyRe        = regexp.MustCompile(`(?is)<body[^>]*>(.*?)</body>`)
	dfMultiNLRe     = regexp.MustCompile(`\n{3,}`)
	dfYTWatchIDRe   = regexp.MustCompile(`(?:[?&]v=|youtu\.be/|/shorts/)([A-Za-z0-9_-]{11})`)
	dfXhsSignPrefRe = regexp.MustCompile(`(?i)^/\d{8,14}/[0-9a-f]{16,64}/`)
	dfBangStyleRe   = regexp.MustCompile(`![^/]+$`)
	dfAtStyleRe     = regexp.MustCompile(`@[^/]+$`)
)

func mediaAssetDedupKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return s
	}
	host := strings.ToLower(u.Hostname())
	p := u.Path
	switch {
	case strings.Contains(host, "xhscdn.com"):
		p = dfXhsSignPrefRe.ReplaceAllString(p, "/")
		p = dfBangStyleRe.ReplaceAllString(p, "")
		return "xhscdn:" + p
	case strings.Contains(host, "pbs.twimg.com"):
		return "twimg:" + p
	case strings.Contains(host, "hdslb.com"):
		return "bili:" + dfAtStyleRe.ReplaceAllString(p, "")
	case strings.Contains(host, "mmbiz.qpic.cn"):
		return "wxpic:" + p
	default:
		return host + p
	}
}

func htmlFragmentToCleanText(frag string) string {
	s := dfScriptStyleRe.ReplaceAllString(frag, "")
	s = dfBlockTagRe.ReplaceAllString(s, "\n")
	s = dfAnyTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	clean := make([]string, 0, len(lines))
	for _, ln := range lines {
		t := strings.TrimSpace(strings.ReplaceAll(ln, "\u00a0", " "))
		if t != "" {
			clean = append(clean, t)
		}
	}
	return dfMultiNLRe.ReplaceAllString(strings.Join(clean, "\n\n"), "\n\n")
}

func extractImagesFromHTML(frag string, maxCount int) []string {
	matches := dfImgSrcRe.FindAllStringSubmatch(frag, -1)
	seen := map[string]bool{}
	out := make([]string, 0, maxCount)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		u := normalizeHTTPURL(html.UnescapeString(m[1]))
		low := strings.ToLower(u)
		if u == "" || seen[u] || strings.Contains(low, "emoji") || strings.Contains(low, "spacer.gif") || strings.Contains(low, "1x1") {
			continue
		}
		seen[u] = true
		out = append(out, u)
		if len(out) >= maxCount {
			break
		}
	}
	return out
}

var wechatMobileUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 MicroMessenger/8.0.48 NetType/WIFI Language/zh_CN"

// canonicalizeWechatArticleFetchURL normalizes mp.weixin.qq.com/s?__biz=... URLs so
// WeChat returns the full HTML instead of a 17KB "环境异常" anti-bot stub (#548).
func canonicalizeWechatArticleFetchURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	host := strings.ToLower(u.Hostname())
	if !strings.HasSuffix(host, "mp.weixin.qq.com") {
		return s
	}
	q := u.Query()
	if q.Get("__biz") != "" && q.Get("mid") != "" && q.Get("sn") != "" {
		if q.Get("chksm") == "" {
			q.Set("chksm", "c")
		}
		if q.Get("scene") == "" {
			q.Set("scene", "27")
		}
		// Keep __biz= unescaped trailing '==' matching WeChat's native canonical URL.
		u.RawQuery = strings.ReplaceAll(q.Encode(), "%3D", "=")
		if u.Fragment == "" {
			u.Fragment = "wechat_redirect"
		}
		return u.String()
	}
	return s
}

func extractHTMLMetaContent(chunk, propName string) string {
	reTag := regexp.MustCompile(`(?is)<meta\b[^>]+>`)
	reProp := regexp.MustCompile(`(?is)(?:property|name)\s*=\s*["']([^"']+)["']`)
	reCont := regexp.MustCompile(`(?is)content\s*=\s*["']([^"']*)["']`)
	for _, tag := range reTag.FindAllString(chunk, 120) {
		pm := reProp.FindStringSubmatch(tag)
		if len(pm) < 2 || !strings.EqualFold(strings.TrimSpace(pm[1]), propName) {
			continue
		}
		if cm := reCont.FindStringSubmatch(tag); len(cm) >= 2 {
			val := strings.TrimSpace(html.UnescapeString(cm[1]))
			if val != "" {
				return val
			}
		}
	}
	return ""
}

func fetchWechatHTMLWithFallback(ctx context.Context, hc *http.Client, targetURL string, maxReadBytes int64) (string, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	fetchURL := canonicalizeWechatArticleFetchURL(targetURL)
	uas := []string{radarBrowserUA, wechatMobileUA}
	var lastErr error
	for _, ua := range uas {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchURL, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Referer", "https://mp.weixin.qq.com/")
		req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")

		resp, err := hc.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("访问公众号文章失败：%w", err)
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxReadBytes))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode >= 400 {
			return "", fmt.Errorf("公众号文章返回 HTTP %d", resp.StatusCode)
		}
		page := string(raw)
		if strings.Contains(page, "环境异常") && strings.Contains(page, "去验证") {
			lastErr = fmt.Errorf("微信文章页触发临时环境验证，请稍后重试或在浏览器打开")
			continue
		}
		return page, nil
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", fmt.Errorf("未能获取公众号文章页面")
}

// HydrateWechatPostCovers fetches free og:image cover URLs and og:description
// summaries from mp.weixin.qq.com article <head> (capped to 192 KB per article)
// for cloud-synced or feed posts missing cover images (#548).
func (s *RadarService) HydrateWechatPostCovers(postIDs []string) {
	if len(postIDs) == 0 {
		return
	}
	now := time.Now()
	s.wxHydrateMu.Lock()
	if s.wxHydrateAttempted == nil {
		s.wxHydrateAttempted = map[string]time.Time{}
	}
	var todo []string
	for _, id := range postIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if prev, ok := s.wxHydrateAttempted[id]; ok && now.Sub(prev) < 6*time.Hour {
			continue
		}
		s.wxHydrateAttempted[id] = now
		todo = append(todo, id)
		if len(todo) >= 24 {
			break
		}
	}
	s.wxHydrateMu.Unlock()
	if len(todo) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()

	hc := s.directHTTP
	if hc == nil {
		hc = s.httpClient
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 2)
	for i, id := range todo {
		post, err := s.GetPost(id)
		if err != nil || post == nil || NormalizePlatform(post.Platform) != PlatformWechatArticle {
			continue
		}
		if strings.TrimSpace(post.CoverURL) != "" || !strings.Contains(strings.ToLower(post.SourceURL), "mp.weixin.qq.com") {
			continue
		}
		wg.Add(1)
		go func(idx int, p *RadarPost) {
			defer wg.Done()
			if idx > 0 {
				select {
				case <-time.After(220 * time.Millisecond):
				case <-ctx.Done():
					return
				}
			}
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			headChunk, err := fetchWechatHTMLWithFallback(ctx, hc, p.SourceURL, 192*1024)
			if err != nil || headChunk == "" {
				return
			}
			cov := normalizeHTTPURL(extractHTMLMetaContent(headChunk, "og:image"))
			if cov == "" {
				cov = normalizeHTTPURL(extractHTMLMetaContent(headChunk, "twitter:image"))
			}
			desc := trimRuneLen(strings.TrimSpace(extractHTMLMetaContent(headChunk, "og:description")), 360)
			if desc == "" {
				desc = trimRuneLen(strings.TrimSpace(extractHTMLMetaContent(headChunk, "description")), 360)
			}
			if cov == "" && desc == "" {
				return
			}
			latest, gErr := s.GetPost(p.ID)
			if gErr != nil || latest == nil {
				return
			}
			changed := false
			if cov != "" && latest.CoverURL == "" {
				latest.CoverURL = cov
				changed = true
			}
			if desc != "" && latest.Summary == "" {
				latest.Summary = desc
				changed = true
			}
			if !changed {
				return
			}
			if err := s.savePost(latest); err == nil {
				s.emit("viral_radar", map[string]any{
					"action": "post_updated",
					"post":   latest,
				})
			}
		}(i, post)
	}
	wg.Wait()
}

var (
	dfWxMPVideoURLRe = regexp.MustCompile(`https?:\\/\\/mpvideo\.qpic\.cn[^"'\s<>]+|https?://mpvideo\.qpic\.cn[^"'\s<>]+`)
	dfWxVideoIDRe    = regexp.MustCompile(`video_id\s*[:=]\s*["'](wxv_[A-Za-z0-9_-]+)["']`)
	dfWxVideoTagRe   = regexp.MustCompile(`(?is)<(?:video|source)\b[^>]+src=["'](https?://[^"']+|//[^"']+)["'][^>]*>`)
	dfWxIframeTagRe  = regexp.MustCompile(`(?is)<iframe\b[^>]*>`)
	dfWxVideoSnapRe  = regexp.MustCompile(`(?is)<(?:mp-common-videosnap|mpvideosnap)\b[^>]*>(?:.*?</(?:mp-common-videosnap|mpvideosnap)>)?`)
	dfWxImgTagFullRe = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	dfWxHeadingRe    = regexp.MustCompile(`(?is)<h([1-3])\b[^>]*>(.*?)</h[1-3]>`)
	dfWxVidParamRe   = regexp.MustCompile(`(?i)[?&]vid=([A-Za-z0-9_-]{8,40})`)
	dfWxAttrPairRe   = regexp.MustCompile(`(?is)([a-z0-9_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

func unescapeWechatJSURL(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, `\/`, `/`)
	s = strings.ReplaceAll(s, `\x26amp;`, `&`)
	s = strings.ReplaceAll(s, `\x26`, `&`)
	s = strings.ReplaceAll(s, `\u0026`, `&`)
	s = html.UnescapeString(s)
	return normalizeHTTPURL(s)
}

func decodeWechatCoverAttr(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if unesc, err := url.QueryUnescape(s); err == nil && unesc != "" {
		s = unesc
	}
	if strings.HasPrefix(s, "http://mmbiz.") {
		s = "https://" + strings.TrimPrefix(s, "http://")
	}
	return normalizeHTTPURL(s)
}

func parseHTMLTagAttrs(tag string) map[string]string {
	out := map[string]string{}
	for _, m := range dfWxAttrPairRe.FindAllStringSubmatch(tag, -1) {
		k := strings.ToLower(strings.TrimSpace(m[1]))
		v := m[2]
		if v == "" {
			v = m[3]
		}
		out[k] = strings.TrimSpace(html.UnescapeString(v))
	}
	return out
}

// extractWechatMPVideoMap maps each WeChat native video_id (wxv_...) in page scripts
// to a single best playable MP4 URL (preferring .f10002.mp4 HD), avoiding duplicate
// quality variants (.f10004/.f10102/.f10104) (#549).
func extractWechatMPVideoMap(page string) (map[string]string, []string) {
	byID := map[string]string{}
	var ordered []string
	seenBase := map[string]bool{}
	addOrdered := func(u string) {
		if u == "" {
			return
		}
		// Deduplicate mpvideo quality variants sharing the same asset stem before ".f10".
		key := u
		if i := strings.Index(u, ".f10"); i > 0 {
			key = u[:i]
		} else if i := strings.IndexByte(u, '?'); i > 0 {
			key = u[:i]
		}
		if seenBase[key] {
			return
		}
		seenBase[key] = true
		ordered = append(ordered, u)
	}

	// Match each video_id: 'wxv_...' block and pick its preferred mpvideo URL.
	locs := dfWxVideoIDRe.FindAllStringSubmatchIndex(page, 20)
	for i, loc := range locs {
		wxvID := page[loc[2]:loc[3]]
		segStart := loc[1]
		segEnd := len(page)
		if i+1 < len(locs) {
			segEnd = locs[i+1][0]
		}
		if segEnd-segStart > 16384 {
			segEnd = segStart + 16384
		}
		seg := page[segStart:segEnd]
		urls := dfWxMPVideoURLRe.FindAllString(seg, 12)
		best := ""
		for _, raw := range urls {
			u := unescapeWechatJSURL(raw)
			if u == "" {
				continue
			}
			if best == "" || strings.Contains(u, ".f10002.mp4") {
				best = u
				if strings.Contains(u, ".f10002.mp4") {
					break
				}
			}
		}
		if best != "" {
			byID[wxvID] = best
			addOrdered(best)
		}
	}
	// Fallback scan if page had mpvideo.qpic.cn without an explicit video_id wrapper.
	for _, raw := range dfWxMPVideoURLRe.FindAllString(page, 24) {
		if u := unescapeWechatJSURL(raw); u != "" {
			addOrdered(u)
		}
	}
	return byID, ordered
}

// extractWechatPageVideos extracts deduplicated playable MP4 streams (mpvideo.qpic.cn,
// <video>) and genuine Tencent Video iframe players (v.qq.com non-wxv vid) (#549).
func extractWechatPageVideos(page, contentHTML string) []string {
	_, ordered := extractWechatMPVideoMap(page)
	seen := map[string]bool{}
	var out []string
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	for _, u := range ordered {
		add(u)
	}
	for _, m := range dfWxVideoTagRe.FindAllStringSubmatch(contentHTML, 10) {
		if len(m) >= 2 {
			if u := normalizeHTTPURL(html.UnescapeString(m[1])); u != "" {
				add(u)
			}
		}
	}
	for _, tag := range dfWxIframeTagRe.FindAllString(contentHTML, 10) {
		attrs := parseHTMLTagAttrs(tag)
		src := firstNonEmptyStr(attrs["data-src"], attrs["src"])
		if src == "" {
			continue
		}
		lowSrc := strings.ToLower(src)
		// Never pass WeChat native wxv_ IDs to Tencent Video (v.qq.com rejects wxv_ as "vid参数非法").
		if strings.Contains(lowSrc, "v.qq.com") {
			if vm := dfWxVidParamRe.FindStringSubmatch(src); len(vm) == 2 && !strings.HasPrefix(strings.ToLower(vm[1]), "wxv_") {
				add("https://v.qq.com/txp/iframe/player.html?vid=" + vm[1] + "&tiny=0&auto=0")
			}
		}
	}
	return out
}

// htmlFragmentToArticleMarkdown preserves headings, inline images, and embedded
// video markers (with real video cover posters) in exact reading order (#549).
func htmlFragmentToArticleMarkdown(frag string, mpVidMap map[string]string, pageVideos []string) string {
	s := dfScriptStyleRe.ReplaceAllString(frag, "")
	usedVideos := map[string]bool{}
	takeNextUnusedVideo := func() string {
		for _, u := range pageVideos {
			if !usedVideos[u] {
				usedVideos[u] = true
				return u
			}
		}
		return ""
	}
	// Replace embedded WeChat Channels video cards (<mp-common-videosnap>).
	s = dfWxVideoSnapRe.ReplaceAllStringFunc(s, func(tag string) string {
		attrs := parseHTMLTagAttrs(tag)
		title := firstNonEmptyStr(attrs["data-title"], attrs["data-desc"], attrs["data-nickname"], "嵌入视频号视频")
		return "\n\n[VIDEOSNAP:" + title + "]\n\n"
	})
	// Replace video iframes in place using real mpvideo MP4 + data-cover poster for wxv_ videos.
	s = dfWxIframeTagRe.ReplaceAllStringFunc(s, func(tag string) string {
		attrs := parseHTMLTagAttrs(tag)
		src := firstNonEmptyStr(attrs["data-src"], attrs["src"])
		cover := decodeWechatCoverAttr(attrs["data-cover"])
		mpvid := strings.TrimSpace(attrs["data-mpvid"])
		if mpvid == "" {
			if vm := dfWxVidParamRe.FindStringSubmatch(src); len(vm) == 2 && strings.HasPrefix(strings.ToLower(vm[1]), "wxv_") {
				mpvid = vm[1]
			}
		}
		if mpvid != "" {
			vu := mpVidMap[mpvid]
			if vu == "" {
				vu = takeNextUnusedVideo()
			} else {
				usedVideos[vu] = true
			}
			if vu != "" {
				meta := cover
				if meta == "" {
					meta = "公众号视频"
				}
				return "\n\n[VIDEO:" + meta + "](" + vu + ")\n\n"
			}
			return "\n\n[VIDEOSNAP:公众号内嵌视频]\n\n"
		}
		lowSrc := strings.ToLower(src)
		if strings.Contains(lowSrc, "v.qq.com") {
			if vm := dfWxVidParamRe.FindStringSubmatch(src); len(vm) == 2 && !strings.HasPrefix(strings.ToLower(vm[1]), "wxv_") {
				tu := "https://v.qq.com/txp/iframe/player.html?vid=" + vm[1] + "&tiny=0&auto=0"
				usedVideos[tu] = true
				return "\n\n[VIDEO:腾讯视频](" + tu + ")\n\n"
			}
		}
		if vu := takeNextUnusedVideo(); vu != "" {
			meta := cover
			if meta == "" {
				meta = "文章内嵌视频"
			}
			return "\n\n[VIDEO:" + meta + "](" + vu + ")\n\n"
		}
		return ""
	})
	// Replace inline <img> tags in place.
	s = dfWxImgTagFullRe.ReplaceAllStringFunc(s, func(tag string) string {
		attrs := parseHTMLTagAttrs(tag)
		raw := firstNonEmptyStr(attrs["data-src"], attrs["data-original"], attrs["src"])
		u := normalizeHTTPURL(raw)
		low := strings.ToLower(u)
		if u == "" || strings.Contains(low, "emoji") || strings.Contains(low, "spacer.gif") || strings.Contains(low, "1x1") || strings.Contains(low, "res.wx.qq.com/mmbizwap/") {
			return ""
		}
		alt := strings.NewReplacer("[", "", "]", "", "\n", " ", "\r", " ").Replace(attrs["alt"])
		return "\n\n![" + alt + "](" + u + ")\n\n"
	})
	// Preserve headings.
	s = dfWxHeadingRe.ReplaceAllStringFunc(s, func(hTag string) string {
		m := dfWxHeadingRe.FindStringSubmatch(hTag)
		if len(m) < 3 {
			return hTag
		}
		inner := strings.TrimSpace(htmlFragmentToCleanText(m[2]))
		if inner == "" {
			return ""
		}
		if m[1] == "3" {
			return "\n\n### " + inner + "\n\n"
		}
		return "\n\n## " + inner + "\n\n"
	})
	s = dfBlockTagRe.ReplaceAllString(s, "\n")
	s = dfAnyTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)

	lines := strings.Split(s, "\n")
	clean := make([]string, 0, len(lines))
	prev := ""
	for _, ln := range lines {
		t := strings.TrimSpace(strings.ReplaceAll(ln, "\u00a0", " "))
		if t == "" || t == prev {
			continue
		}
		prev = t
		clean = append(clean, t)
	}
	for _, u := range pageVideos {
		if !usedVideos[u] {
			usedVideos[u] = true
			clean = append(clean, "[VIDEO:文章内嵌视频]("+u+")")
		}
	}
	return dfMultiNLRe.ReplaceAllString(strings.Join(clean, "\n\n"), "\n\n")
}

var (
	dfWxPicCDNRe       = regexp.MustCompile(`(?is)cdn_url\s*:\s*(?:JsDecode\(\s*)?['"](https?://[^'"]+)['"]`)
	dfWxContentNoEncRe = regexp.MustCompile(`(?is)\bcontent_noencode\s*:\s*(?:JsDecode\(\s*)?['"]([^'"]{4,})['"]`)
	dfWxGalleryImgMDRe = regexp.MustCompile(`(?m)^\s*!\[图\d+\]\(https?://[^)\s]+\)\s*$`)
)

func stripRawWechatGalleryImageMarkdown(s string) string {
	cleaned := dfWxGalleryImgMDRe.ReplaceAllString(s, "")
	return strings.TrimSpace(dfMultiNLRe.ReplaceAllString(cleaned, "\n\n"))
}

// IsNonImageWechatMediaURL returns true when raw points to a WeChat Live Photo
// or video stream (e.g. wxapp.tc.qq.com/.../stodownload, mpvideo.qpic.cn,
// finder.video.qq.com, or video file extensions) rather than a still image (#918).
func IsNonImageWechatMediaURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	pathLow := strings.ToLower(u.Path)
	if host == "mpvideo.qpic.cn" ||
		host == "wxapp.tc.qq.com" || strings.HasSuffix(host, ".wxapp.tc.qq.com") ||
		host == "finder.video.qq.com" || strings.HasSuffix(host, ".finder.video.qq.com") ||
		strings.Contains(pathLow, "stodownload") {
		return true
	}
	for _, ext := range []string{".mp4", ".mov", ".m3u8", ".webm", ".flv", ".mkv", ".avi"} {
		if strings.HasSuffix(pathLow, ext) {
			return true
		}
	}
	return false
}

func isWechatGalleryImageURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	if IsNonImageWechatMediaURL(raw) {
		return false
	}
	host := strings.ToLower(u.Hostname())
	pathLow := strings.ToLower(u.Path)
	queryLow := strings.ToLower(u.RawQuery)
	if host == "mmbiz.qpic.cn" || strings.HasSuffix(host, ".qpic.cn") ||
		host == "res.wx.qq.com" || strings.HasSuffix(host, ".wx.qq.com") ||
		host == "mmbiz.qlogo.cn" || strings.HasSuffix(host, ".qlogo.cn") {
		return true
	}
	if strings.Contains(queryLow, "wx_fmt=") {
		return true
	}
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".avif", ".heic"} {
		if strings.HasSuffix(pathLow, ext) {
			return true
		}
	}
	return false
}

func isWechatVideoBlockKey(k string) bool {
	low := strings.ToLower(strings.TrimSpace(k))
	switch low {
	case "live_photo", "live_photo_info", "livephoto", "livephotoinfo",
		"video", "video_info", "videoinfo", "mp_video", "video_snap":
		return true
	}
	return strings.HasPrefix(low, "live_photo") || strings.HasPrefix(low, "video_")
}

func isJSIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '$'
}

func isJSIdentPart(b byte) bool {
	return isJSIdentStart(b) || (b >= '0' && b <= '9')
}

// skipBalancedJSContainer advances past a balanced {...} or [...] starting at idx.
func skipBalancedJSContainer(s string, idx int) int {
	if idx >= len(s) || (s[idx] != '{' && s[idx] != '[') {
		return idx
	}
	openCh := s[idx]
	closeCh := byte('}')
	if openCh == '[' {
		closeCh = ']'
	}
	depth := 0
	var quote byte
	escaped := false
	for i := idx; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == openCh {
			depth++
		} else if c == closeCh {
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

// stripNestedWechatVideoBlocks strips nested live_photo / video JS object or array
// sub-blocks from picture_page_info_list so their cdn_url streams are never swept
// into still-image galleries (#918).
func stripNestedWechatVideoBlocks(js string) string {
	var b strings.Builder
	b.Grow(len(js))
	n := len(js)
	for i := 0; i < n; {
		c := js[i]
		// Check for quoted or bare key followed by : { or : [
		var key string
		keyEnd := -1
		if c == '\'' || c == '"' {
			q := c
			j := i + 1
			escaped := false
			for j < n {
				ch := js[j]
				if escaped {
					escaped = false
					j++
					continue
				}
				if ch == '\\' {
					escaped = true
					j++
					continue
				}
				if ch == q {
					break
				}
				j++
			}
			if j < n {
				key = js[i+1 : j]
				keyEnd = j + 1
			} else {
				b.WriteString(js[i:])
				break
			}
		} else if isJSIdentStart(c) && (i == 0 || !isJSIdentPart(js[i-1])) {
			j := i + 1
			for j < n && isJSIdentPart(js[j]) {
				j++
			}
			key = js[i:j]
			keyEnd = j
		}

		if keyEnd > 0 && isWechatVideoBlockKey(key) {
			k := keyEnd
			for k < n && (js[k] == ' ' || js[k] == '\t' || js[k] == '\r' || js[k] == '\n') {
				k++
			}
			if k < n && js[k] == ':' {
				k++
				for k < n && (js[k] == ' ' || js[k] == '\t' || js[k] == '\r' || js[k] == '\n') {
					k++
				}
				if k < n && (js[k] == '{' || js[k] == '[') {
					i = skipBalancedJSContainer(js, k)
					b.WriteByte(' ')
					continue
				}
			}
		}

		if keyEnd > 0 && (c == '\'' || c == '"') {
			b.WriteString(js[i:keyEnd])
			i = keyEnd
			continue
		}
		if keyEnd > 0 {
			b.WriteString(js[i:keyEnd])
			i = keyEnd
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func isWechatShellChromeNoise(text string) bool {
	return strings.Contains(text, "微信扫一扫可打开此内容") &&
		(strings.Contains(text, "轻点两下取消赞") || strings.Contains(text, "使用小程序"))
}

func decodeWechatJSString(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	repl := strings.NewReplacer(
		`\x0a`, "\n",
		`\x0A`, "\n",
		`\x0d`, "",
		`\x0D`, "",
		`\x26amp;`, "&",
		`\x26`, "&",
		`\x27`, "'",
		`\x22`, `"`,
		`\x3c`, "<",
		`\x3C`, "<",
		`\x3e`, ">",
		`\x3E`, ">",
		`\/`, "/",
		`\n`, "\n",
		`\r`, "",
		`\t`, "\t",
	)
	s = repl.Replace(s)
	s = html.UnescapeString(s)
	return strings.TrimSpace(s)
}

func extractBalancedJSArray(page, key string) string {
	idx := strings.Index(page, key)
	if idx < 0 {
		return ""
	}
	sub := page[idx+len(key):]
	start := strings.IndexByte(sub, '[')
	if start < 0 || start > 64 {
		return ""
	}
	depth := 0
	var quote byte
	escaped := false
	for i := start; i < len(sub); i++ {
		c := sub[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == '[' {
			depth++
		} else if c == ']' {
			depth--
			if depth == 0 {
				return sub[start : i+1]
			}
		}
	}
	return ""
}

// extractWechatPicturePost extracts text + multi-image galleries from WeChat Official Account
// "小绿书 / 图片消息" posts (item_show_type=8) which do not have #js_content (#559).
func extractWechatPicturePost(page string) (string, []string) {
	var images []string
	seen := map[string]struct{}{}
	if arr := extractBalancedJSArray(page, "picture_page_info_list"); arr != "" {
		cleanArr := stripNestedWechatVideoBlocks(arr)
		for _, m := range dfWxPicCDNRe.FindAllStringSubmatch(cleanArr, 40) {
			if len(m) < 2 {
				continue
			}
			u := normalizeHTTPURL(decodeWechatJSString(m[1]))
			if !isWechatGalleryImageURL(u) {
				continue
			}
			if _, ok := seen[u]; ok {
				continue
			}
			seen[u] = struct{}{}
			images = append(images, u)
		}
	}

	caption := ""
	if m := dfWxContentNoEncRe.FindStringSubmatch(page); len(m) == 2 {
		cand := decodeWechatJSString(m[1])
		if strings.Contains(cand, "<p") || strings.Contains(cand, "<div") || strings.Contains(cand, "<section") {
			cand = htmlFragmentToCleanText(cand)
		}
		caption = strings.TrimSpace(cand)
	}
	if caption == "" {
		if d := decodeWechatJSString(extractHTMLMetaContent(page, "description")); d != "" {
			caption = d
		}
	}
	if caption == "" {
		if d := decodeWechatJSString(extractHTMLMetaContent(page, "og:description")); d != "" {
			caption = d
		}
	}
	if caption != "" {
		if strings.Contains(caption, "<a ") || strings.Contains(caption, "</a>") || strings.Contains(caption, "<br") {
			caption = htmlFragmentToCleanText(caption)
		}
		lines := strings.Split(strings.ReplaceAll(caption, "\r\n", "\n"), "\n")
		clean := make([]string, 0, len(lines))
		for _, ln := range lines {
			t := strings.TrimSpace(ln)
			if t != "" {
				clean = append(clean, t)
			}
		}
		caption = dfMultiNLRe.ReplaceAllString(strings.Join(clean, "\n\n"), "\n\n")
	}

	// Keep FullText as clean prose/hashtags without dumping raw expiring ![图N](https://...) URLs;
	// gallery images live cleanly in MediaURLs (#918).
	return caption, images
}

func fetchWechatPostDeepDirect(ctx context.Context, hc *http.Client, targetURL string, out *DeepFetchWorkerReport, onProgress func(int, string, string)) error {
	if onProgress != nil {
		onProgress(22, "fetching", "正在免费直连获取公众号全文…")
	}
	page, err := fetchWechatHTMLWithFallback(ctx, hc, targetURL, 8<<20)
	if err != nil {
		return err
	}
	if onProgress != nil {
		onProgress(54, "extracting", fmt.Sprintf("页面已下载（%.1f KB），正在提取正文、插图与视频…", float64(len(page))/1024.0))
	}

	if m := dfWxTitleRe.FindStringSubmatch(page); len(m) == 2 {
		out.Title = strings.TrimSpace(htmlFragmentToCleanText(m[1]))
	} else if t := extractHTMLMetaContent(page, "og:title"); t != "" {
		out.Title = t
	}
	if a := extractWechatAuthorName(page); a != "" {
		out.AuthorName = a
	}
	if cov := normalizeHTTPURL(decodeWechatJSString(extractHTMLMetaContent(page, "og:image"))); cov != "" && !IsNonImageWechatMediaURL(cov) {
		out.CoverURL = cov
	} else if m := dfOGImageRe.FindStringSubmatch(page); len(m) == 2 {
		if cov := normalizeHTTPURL(decodeWechatJSString(m[1])); cov != "" && !IsNonImageWechatMediaURL(cov) {
			out.CoverURL = cov
		}
	}
	if desc := decodeWechatJSString(extractHTMLMetaContent(page, "og:description")); desc != "" {
		out.Summary = desc
	}

	contentHTML := ""
	jsContentIdx := strings.Index(page, `id="js_content"`)
	if jsContentIdx < 0 {
		jsContentIdx = strings.Index(page, `id='js_content'`)
	}
	if jsContentIdx >= 0 {
		sub := page[jsContentIdx:]
		if gt := strings.IndexByte(sub, '>'); gt >= 0 {
			sub = sub[gt+1:]
		}
		if end := strings.Index(sub, `<script`); end > 0 {
			contentHTML = sub[:end]
		} else {
			contentHTML = sub
		}
	} else if m := dfWxContentRe.FindStringSubmatch(page); len(m) == 2 {
		contentHTML = m[1]
	}

	if contentHTML != "" {
		mpVidMap, _ := extractWechatMPVideoMap(page)
		pageVideos := extractWechatPageVideos(page, contentHTML)
		if len(pageVideos) > 0 {
			out.VideoURL = pageVideos[0]
		}
		out.ContentType = ContentArticle
		out.FullText = htmlFragmentToArticleMarkdown(contentHTML, mpVidMap, pageVideos)
		out.MediaURLs = extractImagesFromHTML(contentHTML, 40)
	} else {
		// WeChat "小绿书 / 图片消息" (item_show_type=8) has no #js_content; extract picture_page_info_list + caption (#559).
		picMD, picImgs := extractWechatPicturePost(page)
		out.ContentType = ContentGallery
		out.FullText = picMD
		out.MediaURLs = picImgs
		// Prefer picture_page_info_list[0] over mismatched/stale og:image on gallery posts (#918).
		if len(picImgs) > 0 {
			out.CoverURL = picImgs[0]
		}
	}

	if out.FullText == "" && len(out.MediaURLs) == 0 && out.VideoURL == "" {
		return fmt.Errorf("未能从公众号文章页提取正文、插图或视频")
	}
	if onProgress != nil {
		vidHint := ""
		if out.VideoURL != "" {
			vidHint = " · 含视频"
		}
		onProgress(82, "extracting", fmt.Sprintf("已免费提取正文 %d 字 · %d 张插图%s…", len([]rune(out.FullText)), len(out.MediaURLs), vidHint))
	}
	return nil
}

func isFreeWechatChannelsShareURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	p := strings.ToLower(u.Path)
	return (h == "weixin.qq.com" && strings.HasPrefix(p, "/sph/")) ||
		(h == "channels.weixin.qq.com" && strings.HasPrefix(p, "/finder-preview/"))
}

func fetchWechatChannelsPostDeepDirect(ctx context.Context, hc *http.Client, targetURL string, out *DeepFetchWorkerReport, onProgress func(int, string, string)) error {
	if onProgress != nil {
		onProgress(24, "fetching", "正在通过视频号公开分享接口免费获取文案与互动数据…")
	}
	feed, err := ResolveWechatChannelsURL(ctx, hc, targetURL)
	if err != nil {
		return err
	}
	if onProgress != nil {
		onProgress(82, "extracting", "已获取视频号完整文案与互动数据…")
	}
	out.Title = strings.TrimSpace(feed.Title)
	out.Summary = strings.TrimSpace(feed.Summary)
	out.FullText = strings.TrimSpace(firstNonEmptyStr(feed.Summary, feed.Title))
	out.CoverURL = normalizeHTTPURL(feed.CoverURL)
	out.ContentType = ContentVideo
	out.PublishedAt = feed.PublishedAt
	m := feed.Metrics
	out.Metrics = &m
	return nil
}

func fetchBilibiliPostDeepDirect(ctx context.Context, hc *http.Client, post *RadarPost, out *DeepFetchWorkerReport, onProgress func(int, string, string)) error {
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	if onProgress != nil {
		onProgress(22, "fetching", "正在请求 B 站视频详情与互动数据…")
	}
	bvid := ""
	if m := biliBVIDRe.FindStringSubmatch(post.SourceURL); len(m) == 2 {
		bvid = m[1]
	} else if strings.Contains(strings.ToLower(post.SourceURL), "b23.tv") {
		if expanded := ExpandShortURL(ctx, hc, post.SourceURL); expanded != "" {
			if m := biliBVIDRe.FindStringSubmatch(expanded); len(m) == 2 {
				bvid = m[1]
				out.SourceURL = "https://www.bilibili.com/video/" + bvid
			}
		}
	} else if idx := strings.LastIndex(post.CanonicalKey, ":"); idx >= 0 {
		cand := post.CanonicalKey[idx+1:]
		if strings.HasPrefix(cand, "BV") {
			bvid = cand
		}
	}
	if bvid == "" {
		return fmt.Errorf("无法识别 B 站视频 BV 号")
	}

	raw, err := biliGetJSON(ctx, hc, "https://api.bilibili.com/x/web-interface/view?bvid="+url.QueryEscape(bvid), "https://www.bilibili.com/video/"+bvid)
	if err != nil {
		return fmt.Errorf("读取 B 站视频详情失败：%w", err)
	}
	var viewResp struct {
		Code int `json:"code"`
		Data struct {
			AID      int64  `json:"aid"`
			CID      int64  `json:"cid"`
			Title    string `json:"title"`
			Pic      string `json:"pic"`
			Desc     string `json:"desc"`
			Dynamic  string `json:"dynamic"`
			PubDate  int64  `json:"pubdate"`
			Duration int    `json:"duration"`
			Pages    []struct {
				CID int64 `json:"cid"`
			} `json:"pages"`
			Owner struct {
				Name string `json:"name"`
				Face string `json:"face"`
			} `json:"owner"`
			Stat struct {
				View     int64 `json:"view"`
				Like     int64 `json:"like"`
				Favorite int64 `json:"favorite"`
				Reply    int64 `json:"reply"`
				Share    int64 `json:"share"`
			} `json:"stat"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &viewResp) != nil || viewResp.Code != 0 {
		return fmt.Errorf("B 站视频详情接口返回异常")
	}
	d := viewResp.Data
	out.ContentType = ContentVideo
	out.Title = strings.TrimSpace(d.Title)
	if name := strings.TrimSpace(d.Owner.Name); name != "" {
		out.AuthorName = name
	}
	if face := normalizeHTTPURL(d.Owner.Face); face != "" {
		out.AuthorAvatar = face
	}
	out.CoverURL = normalizeHTTPURL(d.Pic)
	if out.CoverURL != "" {
		out.MediaURLs = []string{out.CoverURL}
	}
	if d.PubDate > 0 {
		out.PublishedAt = time.Unix(d.PubDate, 0).UTC().Format(time.RFC3339)
	}
	parts := []string{}
	if s := strings.TrimSpace(d.Desc); s != "" && s != "-" {
		parts = append(parts, s)
	}
	if dyn := strings.TrimSpace(d.Dynamic); dyn != "" && dyn != strings.TrimSpace(d.Desc) {
		parts = append(parts, dyn)
	}
	out.FullText = strings.Join(parts, "\n\n")
	out.Metrics = &Metrics{
		Views:        d.Stat.View,
		Likes:        d.Stat.Like,
		Collects:     d.Stat.Favorite,
		Comments:     d.Stat.Reply,
		Shares:       d.Stat.Share,
		DurationSec:  d.Duration,
		MetricSource: "api",
	}

	// Tags
	if onProgress != nil {
		onProgress(52, "extracting", "已获取视频简介与数据，正在拉取话题标签…")
	}
	if tagRaw, tErr := biliGetJSON(ctx, hc, "https://api.bilibili.com/x/tag/archive/tags?bvid="+url.QueryEscape(bvid), "https://www.bilibili.com/video/"+bvid); tErr == nil {
		var tagResp struct {
			Code int `json:"code"`
			Data []struct {
				TagName string `json:"tag_name"`
			} `json:"data"`
		}
		if json.Unmarshal(tagRaw, &tagResp) == nil && tagResp.Code == 0 {
			for _, tg := range tagResp.Data {
				if name := strings.TrimSpace(tg.TagName); name != "" {
					out.Tags = append(out.Tags, name)
				}
			}
		}
	}

	// Top hot comments (up to 15)
	if d.AID > 0 {
		if onProgress != nil {
			onProgress(74, "comments", "正在拉取 B 站高赞热门评论…")
		}
		repURL := fmt.Sprintf("https://api.bilibili.com/x/v2/reply/main?type=1&oid=%d&mode=3&ps=15", d.AID)
		if cRaw, cErr := biliGetJSON(ctx, hc, repURL, "https://www.bilibili.com/video/"+bvid); cErr == nil {
			var cResp struct {
				Code int `json:"code"`
				Data struct {
					Replies []struct {
						Like   int64 `json:"like"`
						CTime  int64 `json:"ctime"`
						Member struct {
							Uname string `json:"uname"`
						} `json:"member"`
						Content struct {
							Message string `json:"message"`
						} `json:"content"`
					} `json:"replies"`
				} `json:"data"`
			}
			if json.Unmarshal(cRaw, &cResp) == nil && cResp.Code == 0 {
				for _, r := range cResp.Data.Replies {
					msg := strings.TrimSpace(r.Content.Message)
					if msg == "" {
						continue
					}
					ts := ""
					if r.CTime > 0 {
						ts = time.Unix(r.CTime, 0).UTC().Format(time.RFC3339)
					}
					out.TopComments = append(out.TopComments, RadarComment{
						Author:  strings.TrimSpace(r.Member.Uname),
						Content: msg,
						Likes:   r.Like,
						Time:    ts,
					})
				}
			}
		}
	}

	// Download playable muxed MP4 locally so Bilibili videos support offline playback and manual frame capture (#585).
	cid := d.CID
	if cid == 0 && len(d.Pages) > 0 {
		cid = d.Pages[0].CID
	}
	if cid > 0 {
		dlCtx, dlCancel := context.WithTimeout(ctx, 2*time.Minute)
		defer dlCancel()
		dlHC := &http.Client{Timeout: 2 * time.Minute}
		if hc != nil && hc.Transport != nil {
			dlHC.Transport = hc.Transport
		}
		if dst, _, dlErr := DownloadBilibiliMP4ToLocal(dlCtx, dlHC, bvid, cid, appdir.ViralMedia(), func(pct int, msg string) {
			if onProgress != nil {
				mapped := 82 + (pct*15)/100
				if mapped > 97 {
					mapped = 97
				}
				onProgress(mapped, "downloading", msg)
			}
		}); dlErr == nil && dst != "" {
			out.VideoURL = dst
		}
	}
	return nil
}

const biliCacheMaxBytes = 200 << 20 // 200 MB

// ExtractBilibiliBVID extracts a BV ID from a Bilibili video URL or b23.tv short URL (#585).
func ExtractBilibiliBVID(ctx context.Context, hc *http.Client, rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return ""
	}
	if m := biliBVIDRe.FindStringSubmatch(u); len(m) == 2 {
		return m[1]
	}
	if strings.Contains(strings.ToLower(u), "b23.tv") {
		if expanded := ExpandShortURL(ctx, hc, u); expanded != "" {
			if m := biliBVIDRe.FindStringSubmatch(expanded); len(m) == 2 {
				return m[1]
			}
		}
	}
	return ""
}

// FetchBilibiliMP4URL resolves a playable muxed HTML5 MP4 stream URL for a Bilibili video (#585).
func FetchBilibiliMP4URL(ctx context.Context, hc *http.Client, bvid string, cid int64) (string, []string, int64, error) {
	bvid = strings.TrimSpace(bvid)
	if bvid == "" {
		return "", nil, 0, fmt.Errorf("缺少 B 站视频 BV 号")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	referer := "https://www.bilibili.com/video/" + bvid
	if cid <= 0 {
		raw, err := biliGetJSON(ctx, hc, "https://api.bilibili.com/x/web-interface/view?bvid="+url.QueryEscape(bvid), referer)
		if err != nil {
			return "", nil, 0, fmt.Errorf("获取 B 站视频 CID 失败：%w", err)
		}
		var vr struct {
			Code int `json:"code"`
			Data struct {
				CID   int64 `json:"cid"`
				Pages []struct {
					CID int64 `json:"cid"`
				} `json:"pages"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &vr) != nil || vr.Code != 0 {
			return "", nil, 0, fmt.Errorf("B 站视频详情接口返回异常")
		}
		cid = vr.Data.CID
		if cid == 0 && len(vr.Data.Pages) > 0 {
			cid = vr.Data.Pages[0].CID
		}
		if cid <= 0 {
			return "", nil, 0, fmt.Errorf("未找到 B 站视频分 P 信息")
		}
	}

	// Try 720P -> 480P -> 360P muxed HTML5 MP4; skip streams over 200 MB so longer videos fall back cleanly.
	var lastErr error
	for _, qn := range []int{64, 32, 16} {
		playURL := fmt.Sprintf("https://api.bilibili.com/x/player/playurl?bvid=%s&cid=%d&qn=%d&fnval=1&platform=html5&high_quality=1",
			url.QueryEscape(bvid), cid, qn)
		raw, err := biliGetJSON(ctx, hc, playURL, referer)
		if err != nil {
			lastErr = err
			continue
		}
		var pr struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				DURL []struct {
					Size      int64    `json:"size"`
					URL       string   `json:"url"`
					BackupURL []string `json:"backup_url"`
				} `json:"durl"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &pr) != nil || pr.Code != 0 || len(pr.Data.DURL) == 0 {
			if pr.Message != "" {
				lastErr = fmt.Errorf("B 站播放接口：%s", pr.Message)
			}
			continue
		}
		item := pr.Data.DURL[0]
		streamURL := strings.TrimSpace(item.URL)
		if streamURL == "" {
			continue
		}
		if item.Size > biliCacheMaxBytes && qn > 16 {
			lastErr = fmt.Errorf("视频流超过 200MB 上限，尝试更低清晰度")
			continue
		}
		return streamURL, item.BackupURL, item.Size, nil
	}
	if lastErr != nil {
		return "", nil, 0, lastErr
	}
	return "", nil, 0, fmt.Errorf("未获取到 B 站可缓存的 MP4 视频流")
}

// DownloadBilibiliMP4ToLocal downloads a Bilibili muxed HTML5 MP4 directly to destDir (#585).
func DownloadBilibiliMP4ToLocal(ctx context.Context, hc *http.Client, bvid string, cid int64, destDir string, onProgress func(pct int, msg string)) (string, int64, error) {
	if onProgress != nil {
		onProgress(8, "正在解析 B 站 MP4 视频流…")
	}
	primaryURL, backups, expectedSize, err := FetchBilibiliMP4URL(ctx, hc, bvid, cid)
	if err != nil {
		return "", 0, err
	}
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", 0, err
	}

	candidates := make([]string, 0, 1+len(backups))
	candidates = append(candidates, primaryURL)
	for _, b := range backups {
		if s := strings.TrimSpace(b); s != "" {
			candidates = append(candidates, s)
		}
	}

	var lastErr error
	for _, cand := range candidates {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, cand, nil)
		if reqErr != nil {
			lastErr = reqErr
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Referer", "https://www.bilibili.com/video/"+bvid)
		req.Header.Set("Accept", "*/*")

		resp, doErr := hc.Do(req)
		if doErr != nil {
			lastErr = doErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			lastErr = fmt.Errorf("B 站视频 CDN 返回 HTTP %d", resp.StatusCode)
			continue
		}
		totalExpected := resp.ContentLength
		if totalExpected <= 0 {
			totalExpected = expectedSize
		}
		if totalExpected > biliCacheMaxBytes {
			resp.Body.Close()
			return "", 0, fmt.Errorf("B 站视频超过 200MB 本地缓存上限")
		}

		if onProgress != nil {
			mb := ""
			if totalExpected > 0 {
				mb = fmt.Sprintf("（约 %.1f MB）", float64(totalExpected)/(1024*1024))
			}
			onProgress(20, "正在下载 B 站本地 MP4 视频"+mb+"…")
		}

		tmpFile, tmpErr := os.CreateTemp(destDir, "vid_bili_*.tmp")
		if tmpErr != nil {
			resp.Body.Close()
			return "", 0, tmpErr
		}
		tmpPath := tmpFile.Name()
		cleanupTmp := true
		cleanup := func() {
			_ = tmpFile.Close()
			if cleanupTmp {
				_ = os.Remove(tmpPath)
			}
		}

		limited := io.LimitReader(resp.Body, biliCacheMaxBytes+1)
		head := make([]byte, 64)
		nHead, headErr := io.ReadFull(limited, head)
		if headErr != nil && headErr != io.ErrUnexpectedEOF && headErr != io.EOF {
			resp.Body.Close()
			cleanup()
			lastErr = headErr
			continue
		}
		head = head[:nHead]
		lowHead := strings.ToLower(strings.TrimSpace(string(head)))
		if len(head) < 16 || strings.HasPrefix(lowHead, "<html") || strings.HasPrefix(lowHead, "<!doctype") || strings.HasPrefix(lowHead, "{") {
			resp.Body.Close()
			cleanup()
			lastErr = fmt.Errorf("B 站视频流返回内容无效")
			continue
		}
		if _, wErr := tmpFile.Write(head); wErr != nil {
			resp.Body.Close()
			cleanup()
			return "", 0, wErr
		}
		var written int64 = int64(len(head))
		buf := make([]byte, 64*1024)
		lastReportedPct := 20
		var copyErr error
		for {
			n, rErr := limited.Read(buf)
			if n > 0 {
				if _, wErr := tmpFile.Write(buf[:n]); wErr != nil {
					copyErr = wErr
					break
				}
				written += int64(n)
				if written > biliCacheMaxBytes {
					copyErr = fmt.Errorf("B 站视频超过 200MB 本地缓存上限")
					break
				}
				if onProgress != nil && totalExpected > 0 {
					pct := 20 + int((written*76)/totalExpected)
					if pct > 96 {
						pct = 96
					}
					if pct-lastReportedPct >= 8 {
						lastReportedPct = pct
						onProgress(pct, fmt.Sprintf("正在下载 B 站本地 MP4 视频（%.1f / %.1f MB）…",
							float64(written)/(1024*1024), float64(totalExpected)/(1024*1024)))
					}
				}
			}
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				copyErr = rErr
				break
			}
		}
		resp.Body.Close()
		if copyErr != nil {
			cleanup()
			lastErr = copyErr
			continue
		}
		if written < 1024 {
			cleanup()
			lastErr = fmt.Errorf("B 站视频文件不完整")
			continue
		}
		if err := tmpFile.Close(); err != nil {
			cleanup()
			return "", 0, err
		}
		safeBV := strings.Map(func(r rune) rune {
			if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				return r
			}
			return -1
		}, bvid)
		if safeBV == "" {
			safeBV = "video"
		}
		dst := filepath.Join(destDir, fmt.Sprintf("vid_bili_%s_%s.mp4", safeBV, strings.ReplaceAll(uuid.NewString(), "-", "")[:8]))
		if err := os.Rename(tmpPath, dst); err != nil {
			cleanup()
			return "", 0, err
		}
		cleanupTmp = false
		if onProgress != nil {
			onProgress(100, "B 站本地 MP4 视频缓存完成")
		}
		return dst, written, nil
	}
	if lastErr != nil {
		return "", 0, lastErr
	}
	return "", 0, fmt.Errorf("下载 B 站本地 MP4 视频失败")
}

func fetchWebArticleDeepDirect(ctx context.Context, proxyHC, directHC *http.Client, targetURL string, out *DeepFetchWorkerReport, onProgress func(int, string, string)) error {
	hc := proxyHC
	if hc == nil {
		hc = directHC
	}
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	if onProgress != nil {
		onProgress(24, "fetching", "正在请求原文页面…")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("访问原文页失败：%w", err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("原文页返回 HTTP %d", resp.StatusCode)
	}
	if onProgress != nil {
		onProgress(62, "extracting", "页面已下载，正在提取正文与配图…")
	}
	page := string(raw)
	if m := dfOGTitleRe.FindStringSubmatch(page); len(m) == 2 {
		out.Title = strings.TrimSpace(html.UnescapeString(m[1]))
	}
	if m := dfOGImageRe.FindStringSubmatch(page); len(m) == 2 {
		out.CoverURL = normalizeHTTPURL(html.UnescapeString(m[1]))
	}
	frag := page
	if m := dfArticleRe.FindStringSubmatch(page); len(m) == 2 {
		frag = m[1]
	} else if m := dfBodyRe.FindStringSubmatch(page); len(m) == 2 {
		frag = m[1]
	}
	out.FullText = htmlFragmentToCleanText(frag)
	out.MediaURLs = extractImagesFromHTML(frag, 16)
	if out.FullText == "" && len(out.MediaURLs) == 0 {
		return fmt.Errorf("未能从原文页提取有效正文")
	}
	return nil
}

func extractBalancedJSONObject(s string) string {
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return ""
	}
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(s); i++ {
		ch := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if ch == '\\' {
				esc = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start : i+1]
			}
		}
	}
	return ""
}

// ==================== X / TWITTER VIDEO ENRICHMENT (#578) ====================

var (
	xDeepFetchFxAPIBase  = defaultXFxAPIBase
	xDeepFetchVxAPIBase  = defaultXVxAPIBase
	xDeepFetchDirectBase = defaultXDirectBase
	xDeepFetchStatusRe   = xStatusURLRe
)

func parseXStatusForDeepFetch(rawURL string) (userSeg, statusID string, ok bool) {
	return ParseXStatusURL(rawURL)
}

func resolveXPostMetaWithHooks(ctx context.Context, hc *http.Client, rawURL string) (XVideoMeta, error) {
	fx := strings.TrimSpace(xDeepFetchFxAPIBase)
	if fx == "" {
		fx = "-"
	}
	vx := strings.TrimSpace(xDeepFetchVxAPIBase)
	if vx == "" {
		vx = "-"
	}
	dir := strings.TrimSpace(xDeepFetchDirectBase)
	if dir == "" {
		dir = "-"
	}
	return ResolveXVideoMeta(ctx, hc, rawURL, XVideoOptions{
		FxAPIBase:  fx,
		VxAPIBase:  vx,
		DirectBase: dir,
	})
}

func applyXVideoToPost(post *RadarPost, videoURL, thumbURL string, durSec int) bool {
	vu := normalizeHTTPURL(videoURL)
	if vu == "" {
		return false
	}
	post.VideoURL = vu
	if post.ContentType == "" || post.ContentType == ContentNote || (post.ContentType == ContentArticle && len([]rune(post.FullText)) < 1200) {
		post.ContentType = ContentVideo
	}
	if durSec > 0 && post.Metrics.DurationSec <= 0 {
		post.Metrics.DurationSec = durSec
	}
	if th := normalizeHTTPURL(thumbURL); th != "" {
		if post.CoverURL == "" {
			post.CoverURL = th
		}
		if len(post.MediaURLs) == 0 {
			post.MediaURLs = []string{th}
		}
	}
	return true
}

// enrichXPostVideoViaFxTwitter fills post.VideoURL (and duration/thumbnail) for X/Twitter
// posts whose DOM deep-fetch cannot read MSE blob: video streams (#578, #842).
func enrichXPostVideoViaFxTwitter(ctx context.Context, hc *http.Client, post *RadarPost) bool {
	if post == nil || strings.TrimSpace(post.VideoURL) != "" {
		return false
	}
	if _, _, ok := ParseXStatusURL(post.SourceURL); !ok {
		return false
	}
	meta, err := resolveXPostMetaWithHooks(ctx, hc, post.SourceURL)
	if err != nil || strings.TrimSpace(meta.VideoURL) == "" {
		return false
	}
	return applyXVideoToPost(post, meta.VideoURL, meta.ThumbnailURL, meta.DurationSec)
}
