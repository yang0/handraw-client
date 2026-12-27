package server

import (
	"context"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/viral"
)

func (s *Server) viralRadar() *viral.RadarService {
	s.viralRadarMu.Lock()
	defer s.viralRadarMu.Unlock()
	if s.ViralRadar == nil && s.DB != nil {
		proxyHC := &http.Client{Timeout: 25 * time.Second, Transport: netutil.NewTransport()}
		directTr := netutil.NewTransport()
		directTr.Proxy = nil
		directHC := &http.Client{Timeout: 20 * time.Second, Transport: directTr}
		s.ViralRadar = viral.NewRadarService(
			s.DB,
			proxyHC,
			directHC,
			func() string { return filepath.Join(appdir.Cache(), "viral-covers") },
			func(event string, payload any) { s.Emit(event, payload) },
		)
		s.ViralRadar.SetOnDeepFetchDone(func(post *viral.RadarPost) string {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			urls := collectRadarPostMediaURLs(post)
			clearViralCoverNegStatus(urls...)
			s.precacheViralCoversAsync(urls)
			item, _, err := s.saveRadarPostToVault(ctx, post, "", "", "")
			if err != nil {
				return ""
			}
			return item.ID
		})
	}
	return s.ViralRadar
}

func (s *Server) viralRadarOverview(_ http.ResponseWriter, _ *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	accounts, stats, _ := r.Snapshot()
	if accounts == nil {
		accounts = []viral.RadarAccount{}
	}
	return map[string]any{
		"accounts":      accounts,
		"settings":      r.GetSettings(),
		"stats":         stats,
		"deepFetchJobs": r.ListDeepFetchJobs(),
	}, nil
}

func (s *Server) viralRadarAddAccounts(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		Text  string `json:"text"`
		URL   string `json:"url"`
		Group string `json:"group"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(body.Text)
	if raw == "" {
		raw = strings.TrimSpace(body.URL)
	}
	added, warnings, err := r.AddAccountsFromText(req.Context(), raw, body.Group)
	if err != nil {
		return nil, bad(err.Error())
	}
	if added == nil {
		added = []viral.RadarAccount{}
	}
	if warnings == nil {
		warnings = []string{}
	}
	if len(added) > 0 {
		s.trackViralFeature("viral_radar_add", map[string]any{"count": len(added)})
	}
	return map[string]any{
		"ok":           true,
		"added":        added,
		"warnings":     warnings,
		"workerOnline": r.Stats().WorkerOnline,
	}, nil
}

func (s *Server) viralRadarPatchAccount(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	id := strings.TrimSpace(req.PathValue("id"))
	var body struct {
		Name            *string   `json:"name"`
		Group           *string   `json:"group"`
		Enabled         *bool     `json:"enabled"`
		IntervalMinutes *int      `json:"intervalMinutes"`
		LearnTags       *[]string `json:"learnTags"`
		Notes           *string   `json:"notes"`
		IsSelf          *bool     `json:"isSelf"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	acc, err := r.PatchAccountEx(id, viral.RadarAccountPatch{
		Name:            body.Name,
		Group:           body.Group,
		Enabled:         body.Enabled,
		IntervalMinutes: body.IntervalMinutes,
		LearnTags:       body.LearnTags,
		Notes:           body.Notes,
		IsSelf:          body.IsSelf,
	})
	if err != nil {
		return nil, notFound(err.Error())
	}
	return map[string]any{"ok": true, "account": acc}, nil
}

func (s *Server) viralRadarDeleteAccount(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	id := strings.TrimSpace(req.PathValue("id"))
	if err := r.DeleteAccount(id); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) viralRadarSync(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		AccountID string `json:"accountId"`
		Platform  string `json:"platform"`
	}
	_ = decode(req, &body)
	directStarted, extQueued := r.TriggerSync(req.Context(), strings.TrimSpace(body.AccountID), strings.TrimSpace(body.Platform))
	return map[string]any{
		"ok":            true,
		"directStarted": directStarted,
		"extQueued":     extQueued,
		"workerOnline":  r.Stats().WorkerOnline,
	}, nil
}

func (s *Server) viralRadarCancelSync(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		AccountID  string   `json:"accountId"`
		AccountIDs []string `json:"accountIds"`
	}
	_ = decode(req, &body)
	var ids []string
	if id := strings.TrimSpace(body.AccountID); id != "" {
		ids = append(ids, id)
	}
	for _, id := range body.AccountIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			ids = append(ids, trimmed)
		}
	}
	canceled := r.CancelSync(ids)
	return map[string]any{
		"ok":       true,
		"canceled": canceled,
	}, nil
}

func (s *Server) viralRadarListPosts(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	q := req.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res := r.ListPosts(viral.RadarListQuery{
		Platform:       strings.TrimSpace(q.Get("platform")),
		AccountID:      strings.TrimSpace(q.Get("accountId")),
		Group:          strings.TrimSpace(q.Get("group")),
		ContentType:    strings.TrimSpace(q.Get("contentType")),
		Query:          strings.TrimSpace(q.Get("q")),
		TimeRange:      strings.TrimSpace(q.Get("timeRange")),
		OnlyUnread:     q.Get("onlyUnread") == "1" || q.Get("onlyUnread") == "true",
		OnlyOutliers:   q.Get("onlyOutliers") == "1" || q.Get("onlyOutliers") == "true",
		OnlyRising:     q.Get("onlyRising") == "1" || q.Get("onlyRising") == "true",
		OnlyIgnored:    q.Get("onlyIgnored") == "1" || q.Get("onlyIgnored") == "true",
		IncludeIgnored: q.Get("includeIgnored") == "1" || q.Get("includeIgnored") == "true",
		HasFullText:    q.Get("hasFullText") == "1" || strings.EqualFold(q.Get("hasFullText"), "true"),
		Unsaved:        q.Get("unsaved") == "1" || strings.EqualFold(q.Get("unsaved"), "true"),
		SortBy:         strings.TrimSpace(q.Get("sort")),
		Offset:         offset,
		Limit:          limit,
	})
	var hydrateIDs []string
	for _, p := range res.Posts {
		if p.Platform == viral.PlatformWechatArticle && strings.TrimSpace(p.CoverURL) == "" && strings.Contains(strings.ToLower(p.SourceURL), "mp.weixin.qq.com") {
			hydrateIDs = append(hydrateIDs, p.ID)
		}
	}
	if len(hydrateIDs) > 0 {
		go r.HydrateWechatPostCovers(hydrateIDs)
	}
	return res, nil
}

func (s *Server) viralRadarDeletePost(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	id := strings.TrimSpace(req.PathValue("id"))
	if id == "" {
		return nil, bad("缺少动态 ID")
	}
	if err := r.DeletePost(id); err != nil {
		return nil, bad(err.Error())
	}
	return map[string]any{"ok": true, "id": id}, nil
}

func (s *Server) viralRadarMarkRead(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		PostID    string `json:"postId"`
		AccountID string `json:"accountId"`
		Platform  string `json:"platform"`
	}
	_ = decode(req, &body)
	changed := r.MarkRead(strings.TrimSpace(body.PostID), strings.TrimSpace(body.AccountID), strings.TrimSpace(body.Platform))
	return map[string]any{"ok": true, "changed": changed}, nil
}

// POST /api/viral/radar/posts/ignore (#861)
func (s *Server) viralRadarIgnorePosts(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		IDs     []string `json:"ids"`
		PostID  string   `json:"postId"`
		Ignored *bool    `json:"ignored"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	ids := body.IDs
	if strings.TrimSpace(body.PostID) != "" {
		ids = append(ids, strings.TrimSpace(body.PostID))
	}
	if len(ids) == 0 {
		return nil, bad("请提供要操作的动态 ID")
	}
	ignored := true
	if body.Ignored != nil {
		ignored = *body.Ignored
	}
	changed := r.SetPostsIgnored(ids, ignored)
	return map[string]any{"ok": true, "changed": changed, "ignored": ignored}, nil
}

func (s *Server) saveRadarPostToVault(ctx context.Context, post *viral.RadarPost, titleOvr, summaryOvr, rawTextOvr string) (viral.Item, bool, error) {
	title := strings.TrimSpace(titleOvr)
	if title == "" {
		title = post.Title
	}
	summary := strings.TrimSpace(summaryOvr)
	if summary == "" {
		summary = post.Summary
	}
	rawText := strings.TrimSpace(rawTextOvr)
	if rawText == "" {
		rawText = strings.TrimSpace(post.FullText)
		if rawText == "" {
			rawText = post.Summary
		}
	}
	tags := []string{}
	seenTag := map[string]bool{}
	addTag := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" || seenTag[strings.ToLower(t)] {
			return
		}
		seenTag[strings.ToLower(t)] = true
		tags = append(tags, t)
	}
	if post.Group != "" {
		addTag(post.Group)
	}
	if post.OutlierRatio >= 2.0 {
		addTag("超常爆款")
	}
	for _, tg := range post.Tags {
		addTag(tg)
	}
	var localImgs, remoteImgs []string
	for _, rawImg := range post.MediaURLs {
		sImg := strings.TrimSpace(rawImg)
		if sImg == "" {
			continue
		}
		if filepath.IsAbs(sImg) {
			localImgs = append(localImgs, sImg)
		} else {
			remoteImgs = append(remoteImgs, sImg)
		}
	}
	metricsCopy := post.Metrics
	if metricsCopy.Rank == 0 && post.Rank > 0 {
		metricsCopy.Rank = post.Rank
	}
	if metricsCopy.GrowthPct == 0 && post.GrowthPct != 0 {
		metricsCopy.GrowthPct = post.GrowthPct
	}
	var extra map[string]any
	if len(remoteImgs) > 0 || post.Rank > 0 || post.GrowthPct != 0 {
		extra = map[string]any{}
		if len(remoteImgs) > 0 {
			extra["mediaUrls"] = remoteImgs
		}
		if post.Rank > 0 {
			extra["rank"] = post.Rank
		}
		if post.GrowthPct != 0 {
			extra["growthPct"] = post.GrowthPct
		}
	}
	return s.upsertViralFromRequest(ctx, viralUpsertReq{
		Platform:     post.Platform,
		ContentType:  post.ContentType,
		CanonicalKey: post.CanonicalKey,
		Title:        title,
		Summary:      summary,
		RawText:      rawText,
		SourceURL:    post.SourceURL,
		AuthorName:   post.AuthorName,
		AuthorHandle: post.AuthorHandle,
		CoverURL:     post.CoverURL,
		VideoURL: func() string {
			if filepath.IsAbs(strings.TrimSpace(post.VideoURL)) {
				return ""
			}
			return post.VideoURL
		}(),
		VideoPath: func() string {
			if filepath.IsAbs(strings.TrimSpace(post.VideoURL)) {
				return strings.TrimSpace(post.VideoURL)
			}
			return ""
		}(),
		LocalImagePaths: localImgs,
		RemoteImageURLs: remoteImgs,
		PublishedAt:     post.PublishedAt,
		Category:        post.Group,
		Tags:            tags,
		TopComments:     post.TopComments,
		IngestMode:      "radar",
		Metrics:         &metricsCopy,
		Extra:           extra,
	}, "radar")
}

func (s *Server) viralRadarSavePostToVault(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	postID := strings.TrimSpace(req.PathValue("id"))
	post, err := r.GetPost(postID)
	if err != nil {
		return nil, notFound(err.Error())
	}
	var body struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
		RawText string `json:"rawText"`
	}
	_ = decode(req, &body)

	item, merged, err := s.saveRadarPostToVault(req.Context(), post, body.Title, body.Summary, body.RawText)
	if err != nil {
		return nil, err
	}
	r.MarkSavedViral(post.ID, item.ID)
	return map[string]any{"ok": true, "item": item, "merged": merged}, nil
}

func (s *Server) viralRadarGetSettings(_ http.ResponseWriter, _ *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	return map[string]any{
		"settings": r.GetSettings(),
		"stats":    r.Stats(),
	}, nil
}

func (s *Server) viralRadarSaveSettings(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body viral.RadarSettings
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	saved, err := r.SaveSettings(body)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":       true,
		"settings": saved,
		"stats":    r.Stats(),
	}, nil
}

func (s *Server) viralRadarResumeGuard(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var body struct {
		Platform string `json:"platform"`
	}
	_ = decode(req, &body)
	r.ResumePlatformGuard(body.Platform)
	return map[string]any{
		"ok":    true,
		"stats": r.Stats(),
	}, nil
}

func (s *Server) viralRadarPrune(_ http.ResponseWriter, _ *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	report, err := r.PruneHistory()
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":     true,
		"report": report,
		"stats":  r.Stats(),
	}, nil
}

func (s *Server) viralRadarWorkerNext(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return map[string]any{"ok": true, "task": nil}, nil
	}
	ver := strings.TrimSpace(req.Header.Get("X-Handraw-Worker-Version"))
	if ver == "" {
		ver = strings.TrimSpace(req.URL.Query().Get("v"))
	}
	task := r.NextWorkerTask(ver, strings.TrimSpace(req.URL.Query().Get("skip")))
	resp := map[string]any{
		"ok":   true,
		"task": task,
	}
	if resumed := r.GuardResumedAt(); len(resumed) > 0 {
		resp["guardResumedAt"] = resumed
	}
	return resp, nil
}

func (s *Server) viralRadarWorkerReport(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var rep viral.RadarWorkerReport
	if err := decode(req, &rep); err != nil {
		return nil, err
	}
	if strings.TrimSpace(rep.AccountID) == "" {
		return nil, bad("缺少 accountId")
	}
	if rep.WorkerVersion == "" {
		rep.WorkerVersion = strings.TrimSpace(req.Header.Get("X-Handraw-Worker-Version"))
	}
	added, err := r.IngestWorkerReport(rep)
	if err != nil {
		return nil, bad(err.Error())
	}
	if len(rep.Posts) > 0 {
		covers := make([]string, 0, len(rep.Posts))
		for _, p := range rep.Posts {
			if cu := strings.TrimSpace(p.CoverURL); cu != "" {
				covers = append(covers, cu)
			}
		}
		s.precacheViralCoversAsync(covers)
	}
	return map[string]any{"ok": true, "added": added}, nil
}

func (s *Server) viralRadarWorkerAuthHeartbeat(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var hb viral.RadarAuthHeartbeat
	if err := decode(req, &hb); err != nil {
		return nil, err
	}
	if strings.TrimSpace(hb.Platform) == "" {
		return nil, bad("缺少 platform")
	}
	if hb.WorkerVersion == "" {
		hb.WorkerVersion = strings.TrimSpace(req.Header.Get("X-Handraw-Worker-Version"))
	}
	cleared, guardActive, err := r.HandleAuthHeartbeat(hb)
	if err != nil {
		return nil, bad(err.Error())
	}
	return map[string]any{
		"ok":          true,
		"cleared":     cleared,
		"guardActive": guardActive,
	}, nil
}

// ==================== ISOLATED SINGLE-POST DEEP-FETCH LANE (#518) ====================

func (s *Server) viralDeepFetchListJobs(_ http.ResponseWriter, _ *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return map[string]any{"ok": true, "jobs": []viral.DeepFetchJob{}}, nil
	}
	return map[string]any{
		"ok":   true,
		"jobs": r.ListDeepFetchJobs(),
	}, nil
}

func collectRadarPostMediaURLs(post *viral.RadarPost) []string {
	if post == nil {
		return nil
	}
	out := make([]string, 0, 1+len(post.MediaURLs))
	seen := map[string]bool{}
	add := func(raw string) {
		u := strings.TrimSpace(raw)
		if (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) || seen[u] {
			return
		}
		if viral.IsNonImageWechatMediaURL(u) {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	add(post.CoverURL)
	for _, u := range post.MediaURLs {
		add(u)
	}
	return out
}

func (s *Server) viralDeepFetchStart(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	postID := strings.TrimSpace(req.PathValue("id"))
	var body struct {
		Force bool `json:"force"`
	}
	_ = decode(req, &body)
	if body.Force {
		if existingPost, gErr := r.GetPost(postID); gErr == nil && existingPost != nil {
			clearViralCoverNegStatus(collectRadarPostMediaURLs(existingPost)...)
		}
	}
	job, post, err := r.StartDeepFetch(postID, body.Force)
	if err != nil {
		return nil, bad(err.Error())
	}
	if body.Force && post != nil {
		clearViralCoverNegStatus(collectRadarPostMediaURLs(post)...)
	}
	s.trackViralFeature("viral_deepfetch_start", map[string]any{"platform": job.Platform, "engine": job.Engine})
	return map[string]any{
		"ok":           true,
		"job":          job,
		"post":         post,
		"workerOnline": r.Stats().WorkerOnline,
	}, nil
}

func (s *Server) viralDeepFetchCancel(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	id := strings.TrimSpace(req.PathValue("id"))
	job, err := r.CancelDeepFetchJob(id)
	if err != nil {
		return nil, notFound(err.Error())
	}
	return map[string]any{"ok": true, "job": job}, nil
}

func (s *Server) viralDeepFetchWorkerNext(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return map[string]any{"ok": true, "task": nil}, nil
	}
	ver := strings.TrimSpace(req.Header.Get("X-Handraw-Worker-Version"))
	if ver == "" {
		ver = strings.TrimSpace(req.URL.Query().Get("v"))
	}
	task := r.NextDeepFetchWorkerTask(ver, strings.TrimSpace(req.URL.Query().Get("skip")))
	return map[string]any{
		"ok":   true,
		"task": task,
	}, nil
}

func (s *Server) viralDeepFetchWorkerProgress(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var prog viral.DeepFetchWorkerProgress
	if err := decode(req, &prog); err != nil {
		return nil, err
	}
	if strings.TrimSpace(prog.JobID) == "" {
		return nil, bad("缺少 jobId")
	}
	if prog.WorkerVersion == "" {
		prog.WorkerVersion = strings.TrimSpace(req.Header.Get("X-Handraw-Worker-Version"))
	}
	canceled, err := r.ReportDeepFetchProgress(prog)
	if err != nil {
		return nil, bad(err.Error())
	}
	return map[string]any{"ok": true, "canceled": canceled}, nil
}

func (s *Server) viralDeepFetchWorkerReport(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var rep viral.DeepFetchWorkerReport
	if err := decode(req, &rep); err != nil {
		return nil, err
	}
	if strings.TrimSpace(rep.JobID) == "" {
		return nil, bad("缺少 jobId")
	}
	if rep.WorkerVersion == "" {
		rep.WorkerVersion = strings.TrimSpace(req.Header.Get("X-Handraw-Worker-Version"))
	}
	// Persist any captured inline video keyframe data URLs (e.g. YouTube <video> frames) to local disk (#579).
	if len(rep.MediaURLs) > 0 {
		resolved := make([]string, 0, len(rep.MediaURLs))
		for _, m := range rep.MediaURLs {
			trimmed := strings.TrimSpace(m)
			if strings.HasPrefix(trimmed, "data:image/") {
				if saved, pErr := persistViralDataURL(trimmed, "frame"); pErr == nil && saved != "" {
					resolved = append(resolved, saved)
				}
				continue
			}
			if trimmed != "" {
				resolved = append(resolved, trimmed)
			}
		}
		rep.MediaURLs = resolved
	}
	post, err := r.ReportDeepFetchWorkerResult(rep)
	if err != nil {
		return nil, bad(err.Error())
	}
	if post != nil {
		urls := collectRadarPostMediaURLs(post)
		clearViralCoverNegStatus(urls...)
		s.precacheViralCoversAsync(urls)
	}
	return map[string]any{"ok": true, "post": post}, nil
}
