package viral

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	defaultBackfillTargetItems = 80
	minBackfillTargetItems     = 30
	maxBackfillTargetItems     = 200
	backfillLeaseTTL           = 5 * time.Minute
)

func clampBackfillTarget(n int) int {
	if n <= 0 {
		return defaultBackfillTargetItems
	}
	if n < minBackfillTargetItems {
		return minBackfillTargetItems
	}
	if n > maxBackfillTargetItems {
		return maxBackfillTargetItems
	}
	return n
}

func (s *RadarService) saveBackfillJob(job *BackfillJob) error {
	if s.db == nil || job == nil {
		return nil
	}
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.Marshal(job)
	if err != nil {
		return err
	}
	return s.db.PutDoc(&store.Doc{
		Kind:      docKindRadarBackfillJob,
		ID:        job.ID,
		Name:      job.AccountName,
		Data:      raw,
		CreatedAt: firstNonEmptyStr(job.CreatedAt, job.UpdatedAt),
		UpdatedAt: job.UpdatedAt,
	})
}

// GetBackfillJob loads one BackfillJob by ID.
func (s *RadarService) GetBackfillJob(id string) (*BackfillJob, error) {
	if s.db == nil {
		return nil, fmt.Errorf("数据库未初始化")
	}
	doc, err := s.db.GetDoc(docKindRadarBackfillJob, strings.TrimSpace(id))
	if err != nil {
		return nil, fmt.Errorf("未找到全量抓取任务")
	}
	var job BackfillJob
	if err := json.Unmarshal(doc.Data, &job); err != nil {
		return nil, err
	}
	return &job, nil
}

// ListBackfillJobs returns recent full-backfill jobs sorted newest-first (capped to 25).
func (s *RadarService) ListBackfillJobs() []BackfillJob {
	if s.db == nil {
		return []BackfillJob{}
	}
	docs, err := s.db.ListDocs(docKindRadarBackfillJob, false)
	if err != nil {
		return []BackfillJob{}
	}
	out := make([]BackfillJob, 0, len(docs))
	for _, d := range docs {
		var j BackfillJob
		if json.Unmarshal(d.Data, &j) == nil && j.ID != "" {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt > out[j].CreatedAt
	})
	if len(out) > 25 {
		for _, old := range out[25:] {
			if old.Status != BackfillStatusQueued && old.Status != BackfillStatusRunning {
				_ = s.db.DeleteDocHard(docKindRadarBackfillJob, old.ID)
			}
		}
		out = out[:25]
	}
	return out
}

// StartBackfill enqueues an on-demand full historical archive job on the isolated backfill lane.
// Completely independent from radar scheduling, queues, and leases (#518).
func (s *RadarService) StartBackfill(accountID string, targetItems int) (*BackfillJob, error) {
	acc, err := s.GetAccount(strings.TrimSpace(accountID))
	if err != nil {
		return nil, err
	}
	target := clampBackfillTarget(targetItems)

	// Return existing active job idempotently if this account already has one queued/running.
	for _, existing := range s.ListBackfillJobs() {
		if existing.AccountID == acc.ID && (existing.Status == BackfillStatusQueued || existing.Status == BackfillStatusRunning) {
			copyJob := existing
			return &copyJob, nil
		}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	job := &BackfillJob{
		ID:          "bf_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
		AccountID:   acc.ID,
		AccountName: firstNonEmptyStr(acc.Name, acc.PlatformUserID, acc.ProfileURL),
		Platform:    acc.Platform,
		Engine:      acc.Engine,
		Status:      BackfillStatusQueued,
		TargetItems: target,
		Message:     "已加入独立全量抓取队列（不影响日常雷达速度）",
		CreatedAt:   nowStr,
		UpdatedAt:   nowStr,
	}
	if err := s.saveBackfillJob(job); err != nil {
		return nil, err
	}

	if acc.Engine == RadarEngineDirect {
		go s.runDirectBackfillJob(job.ID)
	} else {
		s.backfillMu.Lock()
		s.backfillQueue = append(s.backfillQueue, job.ID)
		s.backfillMu.Unlock()
	}

	s.emit("viral_backfill", map[string]any{
		"action": "started",
		"job":    job,
	})
	return job, nil
}

// CancelBackfillJob cancels an in-flight or queued backfill job cleanly.
func (s *RadarService) CancelBackfillJob(jobID string) (*BackfillJob, error) {
	job, err := s.GetBackfillJob(jobID)
	if err != nil {
		return nil, err
	}
	if job.Status == BackfillStatusDone || job.Status == BackfillStatusError || job.Status == BackfillStatusCanceled {
		return job, nil
	}

	s.backfillMu.Lock()
	if cancel, ok := s.backfillCancels[job.ID]; ok {
		cancel()
		delete(s.backfillCancels, job.ID)
	}
	delete(s.backfillLeases, job.ID)
	nextQ := s.backfillQueue[:0]
	for _, qid := range s.backfillQueue {
		if qid != job.ID {
			nextQ = append(nextQ, qid)
		}
	}
	s.backfillQueue = nextQ
	s.backfillMu.Unlock()

	nowStr := time.Now().UTC().Format(time.RFC3339)
	job.Status = BackfillStatusCanceled
	job.Message = "已由用户手动取消（已入库的历史作品已保留）"
	job.FinishedAt = nowStr
	_ = s.saveBackfillJob(job)

	s.emit("viral_backfill", map[string]any{
		"action": "canceled",
		"job":    job,
	})
	return job, nil
}

// NextBackfillWorkerTask leases at most ONE extension backfill job strictly on the isolated backfill lane.
// Never inspects or blocks the radar lane's leases/queues (#518).
func (s *RadarService) NextBackfillWorkerTask(workerVersion string, skipPlatforms ...string) *BackfillWorkerTask {
	skip := map[string]bool{}
	for _, sp := range skipPlatforms {
		for _, tok := range strings.Split(sp, ",") {
			if t := strings.TrimSpace(tok); t != "" {
				skip[NormalizePlatform(t)] = true
			}
		}
	}
	now := time.Now().UTC()

	s.backfillMu.Lock()
	s.backfillWorkerLastSeen = now
	for id, exp := range s.backfillLeases {
		if now.After(exp) {
			delete(s.backfillLeases, id)
		}
	}
	// Run 1 heavy backfill job at a time in Chrome so memory & tabs stay calm,
	// completely independent from the fast radar lane.
	if len(s.backfillLeases) > 0 {
		s.backfillMu.Unlock()
		return nil
	}
	qCopy := append([]string(nil), s.backfillQueue...)
	s.backfillMu.Unlock()

	jobs := s.ListBackfillJobs()
	byID := map[string]BackfillJob{}
	for _, j := range jobs {
		byID[j.ID] = j
	}

	var chosen *BackfillJob
	// 1. Honor explicit in-memory FIFO queue first.
	for _, jid := range qCopy {
		if j, ok := byID[jid]; ok && j.Engine == RadarEngineExtension && j.Status == BackfillStatusQueued && !skip[j.Platform] {
			copyJ := j
			chosen = &copyJ
			break
		}
	}
	// 2. Pick any persisted queued job (survives client restarts).
	if chosen == nil {
		// Pick oldest queued job first.
		for i := len(jobs) - 1; i >= 0; i-- {
			j := jobs[i]
			if j.Engine == RadarEngineExtension && j.Status == BackfillStatusQueued && !skip[j.Platform] {
				copyJ := j
				chosen = &copyJ
				break
			}
		}
	}
	if chosen == nil {
		return nil
	}

	acc, err := s.GetAccount(chosen.AccountID)
	if err != nil {
		chosen.Status = BackfillStatusError
		chosen.Error = "对应对标号已删除"
		chosen.FinishedAt = now.Format(time.RFC3339)
		_ = s.saveBackfillJob(chosen)
		return nil
	}

	s.backfillMu.Lock()
	if len(s.backfillLeases) > 0 {
		s.backfillMu.Unlock()
		return nil
	}
	s.backfillLeases[chosen.ID] = now.Add(backfillLeaseTTL)
	nextQ := s.backfillQueue[:0]
	for _, qid := range s.backfillQueue {
		if qid != chosen.ID {
			nextQ = append(nextQ, qid)
		}
	}
	s.backfillQueue = nextQ
	s.backfillMu.Unlock()

	nowStr := now.Format(time.RFC3339)
	chosen.Status = BackfillStatusRunning
	chosen.StartedAt = nowStr
	chosen.Message = fmt.Sprintf("Chrome 独立全量线正在深度拉取（目标 %d 条）…", chosen.TargetItems)
	_ = s.saveBackfillJob(chosen)

	s.emit("viral_backfill", map[string]any{
		"action": "running",
		"job":    chosen,
	})

	knownIDs, knownURLs := s.recentAccountKnownWatermark(acc.ID, 250)
	return &BackfillWorkerTask{
		JobID:          chosen.ID,
		AccountID:      acc.ID,
		Platform:       acc.Platform,
		ProfileURL:     acc.ProfileURL,
		PlatformUserID: acc.PlatformUserID,
		Name:           acc.Name,
		TargetItems:    chosen.TargetItems,
		KnownItemIDs:   knownIDs,
		KnownURLs:      knownURLs,
	}
}

// ReportBackfillProgress ingests streamed partial batches and extends the backfill lease.
// Returns canceled=true when the user canceled the job so the extension stops promptly.
func (s *RadarService) ReportBackfillProgress(prog BackfillWorkerProgress) (bool, error) {
	job, err := s.GetBackfillJob(prog.JobID)
	if err != nil {
		return true, err
	}
	if job.Status == BackfillStatusCanceled {
		return true, nil
	}

	s.backfillMu.Lock()
	s.backfillWorkerLastSeen = time.Now().UTC()
	s.backfillLeases[job.ID] = time.Now().UTC().Add(backfillLeaseTTL)
	s.backfillMu.Unlock()

	if len(prog.Posts) > 0 || prog.Profile != nil {
		added, _ := s.ingestBackfillPosts(job.AccountID, prog.Profile, prog.Posts, job.TargetItems, false)
		job.AddedCount += added
	}
	if prog.FetchedCount > job.FetchedCount {
		job.FetchedCount = prog.FetchedCount
	}
	if msg := strings.TrimSpace(prog.Message); msg != "" {
		job.Message = trimRuneLen(msg, 180)
	}
	job.Status = BackfillStatusRunning
	_ = s.saveBackfillJob(job)

	s.emit("viral_backfill", map[string]any{
		"action": "progress",
		"job":    job,
	})
	return false, nil
}

// ReportBackfillWorkerResult finalizes a full-backfill job on the isolated lane.
func (s *RadarService) ReportBackfillWorkerResult(rep BackfillWorkerReport) (int, error) {
	s.backfillMu.Lock()
	delete(s.backfillLeases, rep.JobID)
	s.backfillWorkerLastSeen = time.Now().UTC()
	s.backfillMu.Unlock()

	job, err := s.GetBackfillJob(rep.JobID)
	if err != nil {
		return 0, err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)

	// Respect prior user cancellation while still preserving any partial posts delivered.
	if job.Status == BackfillStatusCanceled || strings.EqualFold(rep.Status, BackfillStatusCanceled) {
		added := 0
		if len(rep.Posts) > 0 {
			added, _ = s.ingestBackfillPosts(job.AccountID, rep.Profile, rep.Posts, job.TargetItems, true)
			job.AddedCount += added
		}
		if rep.FetchedCount > job.FetchedCount {
			job.FetchedCount = rep.FetchedCount
		}
		job.Status = BackfillStatusCanceled
		job.FinishedAt = nowStr
		if job.Message == "" {
			job.Message = "已取消全量抓取"
		}
		_ = s.saveBackfillJob(job)
		s.emit("viral_backfill", map[string]any{"action": "canceled", "job": job})
		return added, nil
	}

	status := strings.ToLower(strings.TrimSpace(rep.Status))
	if status == "" {
		status = RadarStatusOK
	}

	added := 0
	if len(rep.Posts) > 0 || rep.Profile != nil {
		markComplete := status == RadarStatusOK
		added, _ = s.ingestBackfillPosts(job.AccountID, rep.Profile, rep.Posts, job.TargetItems, markComplete)
		job.AddedCount += added
	} else if status == RadarStatusOK {
		_, _ = s.ingestBackfillPosts(job.AccountID, rep.Profile, nil, job.TargetItems, true)
	}
	if rep.FetchedCount > job.FetchedCount {
		job.FetchedCount = rep.FetchedCount
	}

	if status == RadarStatusNeedsLogin || status == RadarStatusError {
		job.Status = BackfillStatusError
		job.Error = trimRuneLen(strings.TrimSpace(rep.Error), 240)
		job.Message = firstNonEmptyStr(strings.TrimSpace(rep.Message), job.Error, "全量抓取未完成")
		job.FinishedAt = nowStr
		_ = s.saveBackfillJob(job)
		s.emit("viral_backfill", map[string]any{"action": "error", "job": job})
		return added, nil
	}

	job.Status = BackfillStatusDone
	job.Error = ""
	job.Message = firstNonEmptyStr(
		strings.TrimSpace(rep.Message),
		fmt.Sprintf("全量抓取完成：共扫描 %d 条，新增归档 %d 条", maxInt(job.FetchedCount, len(rep.Posts)), job.AddedCount),
	)
	job.FinishedAt = nowStr
	_ = s.saveBackfillJob(job)

	s.emit("viral_backfill", map[string]any{"action": "done", "job": job})
	s.emit("viral_radar", map[string]any{"action": "backfill_done", "accountId": job.AccountID, "added": job.AddedCount})
	return added, nil
}

// ingestBackfillPosts merges backfilled historical posts without modifying the radar lane's
// schedule/cooldown/status fields. When markComplete is true, sets FullBackfillAt and expands BackfillCap.
func (s *RadarService) ingestBackfillPosts(accountID string, prof *RadarWorkerProfile, posts []RadarWorkerPost, targetCap int, markComplete bool) (int, error) {
	acc, err := s.GetAccount(accountID)
	if err != nil {
		return 0, err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)

	if prof != nil {
		if n := strings.TrimSpace(prof.Name); n != "" && n != "抖音" && n != "小红书" && n != "X" && n != "Twitter" && !strings.Contains(n, "记录美好生活") && !strings.HasPrefix(n, "Log in") {
			acc.Name = n
		}
		if strings.TrimSpace(prof.Handle) != "" {
			acc.Handle = strings.TrimSpace(prof.Handle)
		}
		if strings.TrimSpace(prof.AvatarURL) != "" {
			acc.AvatarURL = normalizeHTTPURL(prof.AvatarURL)
		}
		if strings.TrimSpace(prof.Bio) != "" {
			acc.Bio = trimRuneLen(strings.TrimSpace(prof.Bio), 180)
		}
		if prof.Followers > 0 {
			acc.Followers = prof.Followers
		}
	}

	existingByID := map[string]RadarPost{}
	for _, p := range s.loadAllPosts() {
		if p.AccountID == acc.ID {
			existingByID[p.ID] = p
		}
	}

	added := 0
	dirtyIDs := map[string]bool{}
	for _, wp := range posts {
		title := strings.TrimSpace(wp.Title)
		srcURL := CanonicalizeURL(wp.SourceURL)
		if title == "" && srcURL == "" {
			continue
		}
		ck := CanonicalKeyFor(acc.Platform, srcURL, wp.ItemID)
		if ck == "" {
			continue
		}
		postID := "rp_" + strings.ReplaceAll(ck, ":", "_")
		prev, existed := existingByID[postID]

		pubAt := strings.TrimSpace(wp.PublishedAt)
		if pubAt == "" {
			if existed && prev.PublishedAt != "" {
				pubAt = prev.PublishedAt
			} else {
				pubAt = nowStr
			}
		}
		var mediaURLs []string
		seenMedia := map[string]bool{}
		for _, mu := range wp.MediaURLs {
			u := normalizeHTTPURL(mu)
			if u == "" || seenMedia[u] {
				continue
			}
			seenMedia[u] = true
			mediaURLs = append(mediaURLs, u)
			if len(mediaURLs) >= 9 {
				break
			}
		}
		if len(mediaURLs) == 0 && len(prev.MediaURLs) > 0 {
			mediaURLs = prev.MediaURLs
		}
		coverURL := firstNonEmptyStr(normalizeHTTPURL(wp.CoverURL), prev.CoverURL)
		if coverURL == "" && len(mediaURLs) > 0 {
			coverURL = mediaURLs[0]
		}
		fullText := firstNonEmptyStr(trimRuneLen(strings.TrimSpace(wp.FullText), 16000), prev.FullText)
		post := RadarPost{
			ID:           postID,
			CanonicalKey: ck,
			AccountID:    acc.ID,
			Platform:     acc.Platform,
			AuthorName:   acc.Name,
			AuthorHandle: acc.Handle,
			AuthorAvatar: acc.AvatarURL,
			Group:        acc.Group,
			ContentType:  InferContentType(acc.Platform, wp.ContentType),
			Title:        firstNonEmptyStr(title, prev.Title, "未命名作品"),
			Summary:      firstNonEmptyStr(strings.TrimSpace(wp.Summary), prev.Summary),
			FullText:     fullText,
			SourceURL:    firstNonEmptyStr(srcURL, prev.SourceURL),
			CoverURL:     coverURL,
			MediaURLs:    mediaURLs,
			CoverWidth:   wp.CoverWidth,
			CoverHeight:  wp.CoverHeight,
			PublishedAt:  pubAt,
			FetchedAt:    nowStr,
			Metrics:      mergeRadarMetrics(prev.Metrics, wp.Metrics),
			IsRead:       prev.IsRead,
			SavedViralID: prev.SavedViralID,
		}
		if post.CoverWidth <= 0 && prev.CoverWidth > 0 {
			post.CoverWidth = prev.CoverWidth
			post.CoverHeight = prev.CoverHeight
		}
		existingByID[postID] = post
		dirtyIDs[postID] = true
		if !existed {
			added++
		}
	}

	accPosts := make([]RadarPost, 0, len(existingByID))
	prevOutliers := make(map[string]float64, len(existingByID))
	for id, p := range existingByID {
		prevOutliers[id] = p.OutlierRatio
		accPosts = append(accPosts, p)
	}
	acc.BaselineEngagement = ComputeOutlierRatios(accPosts)
	if markComplete {
		acc.FullBackfillAt = nowStr
		wantCap := maxInt(acc.BackfillCap, maxInt(targetCap, len(accPosts)))
		if wantCap > 300 {
			wantCap = 300
		}
		acc.BackfillCap = wantCap
	}
	for i := range accPosts {
		p := &accPosts[i]
		if dirtyIDs[p.ID] || p.OutlierRatio != prevOutliers[p.ID] {
			p.AuthorName = acc.Name
			p.AuthorHandle = acc.Handle
			p.AuthorAvatar = acc.AvatarURL
			p.Group = acc.Group
			_ = s.savePost(p)
		}
	}
	_ = s.saveAccount(acc)
	return added, nil
}

func (s *RadarService) runDirectBackfillJob(jobID string) {
	job, err := s.GetBackfillJob(jobID)
	if err != nil {
		return
	}
	acc, err := s.GetAccount(job.AccountID)
	if err != nil {
		job.Status = BackfillStatusError
		job.Error = "对应对标号已删除"
		job.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		_ = s.saveBackfillJob(job)
		s.emit("viral_backfill", map[string]any{"action": "error", "job": job})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	s.backfillMu.Lock()
	s.backfillCancels[job.ID] = cancel
	s.backfillMu.Unlock()
	defer func() {
		cancel()
		s.backfillMu.Lock()
		delete(s.backfillCancels, job.ID)
		s.backfillMu.Unlock()
	}()

	job.Status = BackfillStatusRunning
	job.StartedAt = time.Now().UTC().Format(time.RFC3339)
	job.Message = fmt.Sprintf("直连全量线正在深度拉取（目标 %d 条）…", job.TargetItems)
	_ = s.saveBackfillJob(job)
	s.emit("viral_backfill", map[string]any{"action": "running", "job": job})

	onBatch := func(prof *RadarWorkerProfile, batch []RadarWorkerPost, fetched int, msg string) {
		_, _ = s.ReportBackfillProgress(BackfillWorkerProgress{
			JobID:        job.ID,
			FetchedCount: fetched,
			Message:      msg,
			Profile:      prof,
			Posts:        batch,
		})
	}

	var res DirectFetchResult
	switch acc.Platform {
	case PlatformBilibili:
		res, err = fetchBilibiliBackfillDirect(ctx, s.directHTTP, acc, job.TargetItems, onBatch)
	case PlatformWechatArticle:
		res, err = fetchWechatAlbumBackfillDirect(ctx, s.directHTTP, acc, job.TargetItems, onBatch)
	case PlatformYouTube:
		res, err = FetchYouTubeDirect(ctx, s.httpClient, acc)
	case PlatformRSS:
		res, err = FetchRSSDirect(ctx, s.httpClient, s.directHTTP, acc)
	case PlatformWechatChannels:
		res, err = FetchWechatChannelsDirect(ctx, s.directHTTP, acc)
	default:
		err = fmt.Errorf("平台 %s 需通过 Chrome 灵感捕手全量线执行", acc.Platform)
	}

	rep := BackfillWorkerReport{
		JobID:        job.ID,
		AccountID:    acc.ID,
		Profile:      &res.Profile,
		Posts:        res.Posts,
		FetchedCount: len(res.Posts),
	}
	if ctx.Err() == context.Canceled {
		rep.Status = BackfillStatusCanceled
	} else if err != nil {
		rep.Status = RadarStatusError
		rep.Error = err.Error()
	} else {
		rep.Status = RadarStatusOK
	}
	_, _ = s.ReportBackfillWorkerResult(rep)
}

// fetchBilibiliBackfillDirect paginates Bilibili keyless seasons_series + masterpiece up to targetItems.
func fetchBilibiliBackfillDirect(
	ctx context.Context,
	directHC *http.Client,
	acc *RadarAccount,
	targetItems int,
	onProgress func(prof *RadarWorkerProfile, batch []RadarWorkerPost, fetched int, msg string),
) (DirectFetchResult, error) {
	if directHC == nil {
		directHC = &http.Client{Timeout: 20 * time.Second}
	}
	res := DirectFetchResult{}
	mid := strings.TrimSpace(acc.PlatformUserID)
	if mid == "" {
		return res, fmt.Errorf("缺少 B 站 UP 主 mid")
	}
	res.Profile.PlatformUserID = mid

	// 1. Profile card
	cardURL := "https://api.bilibili.com/x/web-interface/card?mid=" + mid
	if raw, err := biliGetJSON(ctx, directHC, cardURL, "https://space.bilibili.com/"+mid); err == nil {
		var cardResp struct {
			Code int `json:"code"`
			Data struct {
				Card struct {
					Name string `json:"name"`
					Face string `json:"face"`
					Sign string `json:"sign"`
					Fans int64  `json:"fans"`
				} `json:"card"`
				Follower int64 `json:"follower"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &cardResp) == nil && cardResp.Code == 0 {
			res.Profile.Name = strings.TrimSpace(cardResp.Data.Card.Name)
			res.Profile.AvatarURL = normalizeHTTPURL(cardResp.Data.Card.Face)
			res.Profile.Bio = trimRuneLen(strings.TrimSpace(cardResp.Data.Card.Sign), 180)
			if cardResp.Data.Follower > 0 {
				res.Profile.Followers = cardResp.Data.Follower
			} else {
				res.Profile.Followers = cardResp.Data.Card.Fans
			}
		}
	}

	seenBV := map[string]bool{}
	var collected []RadarWorkerPost
	addArchive := func(bvid, title, pic string, pubdate int64, duration int, views, likes, favs, replies int64) (RadarWorkerPost, bool) {
		bvid = strings.TrimSpace(bvid)
		title = strings.TrimSpace(title)
		if bvid == "" || title == "" || seenBV[bvid] {
			return RadarWorkerPost{}, false
		}
		seenBV[bvid] = true
		pubStr := ""
		if pubdate > 0 {
			pubStr = time.Unix(pubdate, 0).UTC().Format(time.RFC3339)
		}
		p := RadarWorkerPost{
			ItemID:      bvid,
			Title:       title,
			SourceURL:   "https://www.bilibili.com/video/" + bvid,
			CoverURL:    normalizeHTTPURL(pic),
			CoverWidth:  16,
			CoverHeight: 10,
			ContentType: ContentVideo,
			PublishedAt: pubStr,
			Metrics: Metrics{
				Views:        views,
				Likes:        likes,
				Collects:     favs,
				Comments:     replies,
				DurationSec:  duration,
				MetricSource: "api",
			},
		}
		collected = append(collected, p)
		return p, true
	}

	// 2. Paginate seasons_series up to 6 pages
	for page := 1; page <= 6 && len(collected) < targetItems; page++ {
		if ctx.Err() != nil {
			break
		}
		if page > 1 {
			select {
			case <-ctx.Done():
				break
			case <-time.After(450 * time.Millisecond):
			}
		}
		ssURL := fmt.Sprintf("https://api.bilibili.com/x/polymer/web-space/home/seasons_series?mid=%s&page_num=%d&page_size=20", mid, page)
		raw, err := biliGetJSON(ctx, directHC, ssURL, "https://space.bilibili.com/"+mid)
		if err != nil {
			break
		}
		var ssResp struct {
			Code int `json:"code"`
			Data struct {
				ItemsLists struct {
					SeasonsList []struct {
						Archives []struct {
							BVID     string `json:"bvid"`
							Title    string `json:"title"`
							Pic      string `json:"pic"`
							PubDate  int64  `json:"pubdate"`
							Duration int    `json:"duration"`
							Stat     struct {
								View int64 `json:"view"`
							} `json:"stat"`
						} `json:"archives"`
					} `json:"seasons_list"`
					SeriesList []struct {
						Archives []struct {
							BVID     string `json:"bvid"`
							Title    string `json:"title"`
							Pic      string `json:"pic"`
							PubDate  int64  `json:"pubdate"`
							Duration int    `json:"duration"`
							Stat     struct {
								View int64 `json:"view"`
							} `json:"stat"`
						} `json:"archives"`
					} `json:"series_list"`
				} `json:"items_lists"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &ssResp) != nil || ssResp.Code != 0 {
			break
		}
		var pageBatch []RadarWorkerPost
		for _, s := range ssResp.Data.ItemsLists.SeasonsList {
			for _, a := range s.Archives {
				if p, ok := addArchive(a.BVID, a.Title, a.Pic, a.PubDate, a.Duration, a.Stat.View, 0, 0, 0); ok {
					pageBatch = append(pageBatch, p)
				}
			}
		}
		for _, s := range ssResp.Data.ItemsLists.SeriesList {
			for _, a := range s.Archives {
				if p, ok := addArchive(a.BVID, a.Title, a.Pic, a.PubDate, a.Duration, a.Stat.View, 0, 0, 0); ok {
					pageBatch = append(pageBatch, p)
				}
			}
		}
		if len(pageBatch) == 0 {
			break
		}
		if onProgress != nil {
			onProgress(&res.Profile, pageBatch, len(collected), fmt.Sprintf("B 站全量抓取第 %d 页（已扫描 %d 条）…", page, len(collected)))
		}
	}

	// 3. Also pull masterpiece videos
	mpURL := "https://api.bilibili.com/x/space/masterpiece?vmid=" + mid
	if raw, err := biliGetJSON(ctx, directHC, mpURL, "https://space.bilibili.com/"+mid); err == nil {
		var mpResp struct {
			Code int `json:"code"`
			Data []struct {
				BVID     string `json:"bvid"`
				Title    string `json:"title"`
				Pic      string `json:"pic"`
				PubDate  int64  `json:"pubdate"`
				Duration int    `json:"duration"`
				Stat     struct {
					View     int64 `json:"view"`
					Like     int64 `json:"like"`
					Favorite int64 `json:"favorite"`
					Reply    int64 `json:"reply"`
				} `json:"stat"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &mpResp) == nil && mpResp.Code == 0 {
			for _, a := range mpResp.Data {
				_, _ = addArchive(a.BVID, a.Title, a.Pic, a.PubDate, a.Duration, a.Stat.View, a.Stat.Like, a.Stat.Favorite, a.Stat.Reply)
			}
		}
	}

	sort.Slice(collected, func(i, j int) bool {
		return collected[i].PublishedAt > collected[j].PublishedAt
	})
	if len(collected) > targetItems {
		collected = collected[:targetItems]
	}
	res.Posts = collected
	if res.Profile.Name == "" && len(res.Posts) == 0 {
		return res, fmt.Errorf("未获取到该 B 站 UP 主公开数据")
	}
	return res, nil
}

// fetchWechatAlbumBackfillDirect paginates public mp.weixin.qq.com/mp/appmsgalbum across begin_msgid pages.
func fetchWechatAlbumBackfillDirect(
	ctx context.Context,
	directHC *http.Client,
	acc *RadarAccount,
	targetItems int,
	onProgress func(prof *RadarWorkerProfile, batch []RadarWorkerPost, fetched int, msg string),
) (DirectFetchResult, error) {
	if directHC == nil {
		directHC = &http.Client{Timeout: 20 * time.Second}
	}
	biz, albumIDs := parseWechatAlbumList(acc.ProfileURL, acc.PlatformUserID)
	if biz == "" || len(albumIDs) == 0 {
		return FetchWechatAlbumDirect(ctx, directHC, acc)
	}

	merged := DirectFetchResult{
		Profile: RadarWorkerProfile{
			PlatformUserID: "album:" + biz + ":" + strings.Join(albumIDs, ","),
		},
	}
	seen := map[string]bool{}

	for _, albumID := range albumIDs {
		if len(merged.Posts) >= targetItems || ctx.Err() != nil {
			break
		}
		beginMsgID := ""
		beginItemIdx := ""
		for page := 1; page <= 8 && len(merged.Posts) < targetItems && ctx.Err() == nil; page++ {
			if page > 1 {
				select {
				case <-ctx.Done():
					break
				case <-time.After(500 * time.Millisecond):
				}
			}
			apiURL := fmt.Sprintf(
				"https://mp.weixin.qq.com/mp/appmsgalbum?__biz=%s&action=getalbum&album_id=%s&count=20&f=json",
				url.QueryEscape(biz),
				url.QueryEscape(albumID),
			)
			if beginMsgID != "" {
				apiURL += "&begin_msgid=" + url.QueryEscape(beginMsgID)
				if beginItemIdx != "" {
					apiURL += "&begin_itemidx=" + url.QueryEscape(beginItemIdx)
				}
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
			if err != nil {
				break
			}
			req.Header.Set("User-Agent", radarBrowserUA)
			req.Header.Set("Referer", "https://mp.weixin.qq.com/")
			req.Header.Set("Accept", "application/json, text/plain, */*")
			resp, err := directHC.Do(req)
			if err != nil || resp.StatusCode >= 400 {
				if resp != nil {
					resp.Body.Close()
				}
				break
			}
			raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			resp.Body.Close()
			if readErr != nil {
				break
			}
			part, pErr := ParseWechatAlbumJSON(raw, biz, albumID)
			if pErr != nil || len(part.Posts) == 0 {
				break
			}
			if merged.Profile.Name == "" && part.Profile.Name != "" {
				merged.Profile.Name = part.Profile.Name
			}
			if merged.Profile.AvatarURL == "" && part.Profile.AvatarURL != "" {
				merged.Profile.AvatarURL = part.Profile.AvatarURL
			}
			var batch []RadarWorkerPost
			for _, p := range part.Posts {
				dedup := firstNonEmptyStr(p.ItemID, p.SourceURL, p.Title)
				if dedup == "" || seen[dedup] {
					continue
				}
				seen[dedup] = true
				merged.Posts = append(merged.Posts, p)
				batch = append(batch, p)
			}
			if len(batch) == 0 {
				break
			}
			if onProgress != nil {
				onProgress(&merged.Profile, batch, len(merged.Posts), fmt.Sprintf("公众号合集全量抓取第 %d 页（已扫描 %d 篇）…", page, len(merged.Posts)))
			}
			// Extract last msgid/itemidx for next page cursor.
			var cursorProbe struct {
				GetAlbumResp struct {
					ArticleList []struct {
						MsgID   string `json:"msgid"`
						ItemIdx string `json:"itemidx"`
					} `json:"article_list"`
					ContinueFlag any `json:"continue_flag"`
				} `json:"getalbum_resp"`
			}
			if json.Unmarshal(raw, &cursorProbe) != nil || len(cursorProbe.GetAlbumResp.ArticleList) == 0 {
				break
			}
			if fmt.Sprint(cursorProbe.GetAlbumResp.ContinueFlag) == "0" {
				break
			}
			last := cursorProbe.GetAlbumResp.ArticleList[len(cursorProbe.GetAlbumResp.ArticleList)-1]
			if last.MsgID == "" || last.MsgID == beginMsgID {
				break
			}
			beginMsgID = last.MsgID
			beginItemIdx = firstNonEmptyStr(last.ItemIdx, "1")
		}
	}

	sort.Slice(merged.Posts, func(i, j int) bool {
		return merged.Posts[i].PublishedAt > merged.Posts[j].PublishedAt
	})
	if len(merged.Posts) > targetItems {
		merged.Posts = merged.Posts[:targetItems]
	}
	if len(merged.Posts) == 0 {
		return merged, fmt.Errorf("未读取到该公众号合集的历史文章")
	}
	return merged, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
