package server

import (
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
	}
	return s.ViralRadar
}

func (s *Server) viralRadarOverview(_ http.ResponseWriter, _ *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	accounts := r.ListAccounts()
	if accounts == nil {
		accounts = []viral.RadarAccount{}
	}
	return map[string]any{
		"accounts":     accounts,
		"settings":     r.GetSettings(),
		"stats":        r.Stats(),
		"backfillJobs": r.ListBackfillJobs(),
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
		"ok":       true,
		"added":    added,
		"warnings": warnings,
	}, nil
}

func (s *Server) viralRadarPatchAccount(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	id := strings.TrimSpace(req.PathValue("id"))
	var body struct {
		Name            *string `json:"name"`
		Group           *string `json:"group"`
		Enabled         *bool   `json:"enabled"`
		IntervalMinutes *int    `json:"intervalMinutes"`
	}
	if err := decode(req, &body); err != nil {
		return nil, err
	}
	acc, err := r.PatchAccount(id, body.Name, body.Group, body.Enabled, body.IntervalMinutes)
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

func (s *Server) viralRadarListPosts(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	q := req.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res := r.ListPosts(viral.RadarListQuery{
		Platform:     strings.TrimSpace(q.Get("platform")),
		AccountID:    strings.TrimSpace(q.Get("accountId")),
		Group:        strings.TrimSpace(q.Get("group")),
		Query:        strings.TrimSpace(q.Get("q")),
		TimeRange:    strings.TrimSpace(q.Get("timeRange")),
		OnlyUnread:   q.Get("onlyUnread") == "1" || q.Get("onlyUnread") == "true",
		OnlyOutliers: q.Get("onlyOutliers") == "1" || q.Get("onlyOutliers") == "true",
		Offset:       offset,
		Limit:        limit,
	})
	return res, nil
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

	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = post.Title
	}
	summary := strings.TrimSpace(body.Summary)
	if summary == "" {
		summary = post.Summary
	}
	rawText := strings.TrimSpace(body.RawText)
	if rawText == "" {
		rawText = strings.TrimSpace(post.FullText)
		if rawText == "" {
			rawText = post.Summary
		}
	}
	tags := []string{}
	if post.Group != "" {
		tags = append(tags, post.Group)
	}
	if post.OutlierRatio >= 2.0 {
		tags = append(tags, "超常爆款")
	}
	item, merged, err := s.upsertViralFromRequest(req.Context(), viralUpsertReq{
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
		PublishedAt:  post.PublishedAt,
		Category:     post.Group,
		Tags:         tags,
		IngestMode:   "radar",
		Metrics:      &post.Metrics,
	}, "radar")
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
	return map[string]any{
		"ok":   true,
		"task": task,
	}, nil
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
	return map[string]any{"ok": true, "added": added}, nil
}

// ==================== ISOLATED FULL BACKFILL LANE (#518) ====================

func (s *Server) viralBackfillListJobs(_ http.ResponseWriter, _ *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return map[string]any{"ok": true, "jobs": []viral.BackfillJob{}}, nil
	}
	return map[string]any{
		"ok":   true,
		"jobs": r.ListBackfillJobs(),
	}, nil
}

func (s *Server) viralBackfillStart(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	id := strings.TrimSpace(req.PathValue("id"))
	var body struct {
		TargetItems int `json:"targetItems"`
	}
	_ = decode(req, &body)
	job, err := r.StartBackfill(id, body.TargetItems)
	if err != nil {
		return nil, bad(err.Error())
	}
	s.trackViralFeature("viral_backfill_start", map[string]any{"platform": job.Platform, "target": job.TargetItems})
	return map[string]any{
		"ok":           true,
		"job":          job,
		"workerOnline": r.Stats().WorkerOnline,
	}, nil
}

func (s *Server) viralBackfillCancel(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	id := strings.TrimSpace(req.PathValue("id"))
	job, err := r.CancelBackfillJob(id)
	if err != nil {
		return nil, notFound(err.Error())
	}
	return map[string]any{"ok": true, "job": job}, nil
}

func (s *Server) viralBackfillWorkerNext(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return map[string]any{"ok": true, "task": nil}, nil
	}
	ver := strings.TrimSpace(req.Header.Get("X-Handraw-Worker-Version"))
	if ver == "" {
		ver = strings.TrimSpace(req.URL.Query().Get("v"))
	}
	task := r.NextBackfillWorkerTask(ver, strings.TrimSpace(req.URL.Query().Get("skip")))
	return map[string]any{
		"ok":   true,
		"task": task,
	}, nil
}

func (s *Server) viralBackfillWorkerProgress(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var prog viral.BackfillWorkerProgress
	if err := decode(req, &prog); err != nil {
		return nil, err
	}
	if strings.TrimSpace(prog.JobID) == "" {
		return nil, bad("缺少 jobId")
	}
	if prog.WorkerVersion == "" {
		prog.WorkerVersion = strings.TrimSpace(req.Header.Get("X-Handraw-Worker-Version"))
	}
	canceled, err := r.ReportBackfillProgress(prog)
	if err != nil {
		return nil, bad(err.Error())
	}
	return map[string]any{"ok": true, "canceled": canceled}, nil
}

func (s *Server) viralBackfillWorkerReport(_ http.ResponseWriter, req *http.Request) (any, error) {
	r := s.viralRadar()
	if r == nil {
		return nil, bad("对标雷达服务尚未初始化")
	}
	var rep viral.BackfillWorkerReport
	if err := decode(req, &rep); err != nil {
		return nil, err
	}
	if strings.TrimSpace(rep.JobID) == "" {
		return nil, bad("缺少 jobId")
	}
	if rep.WorkerVersion == "" {
		rep.WorkerVersion = strings.TrimSpace(req.Header.Get("X-Handraw-Worker-Version"))
	}
	added, err := r.ReportBackfillWorkerResult(rep)
	if err != nil {
		return nil, bad(err.Error())
	}
	return map[string]any{"ok": true, "added": added}, nil
}
