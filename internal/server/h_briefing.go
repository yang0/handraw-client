package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
)

func viralRadarQuickQuery() viral.RadarListQuery {
	return viral.RadarListQuery{
		TimeRange: "30d",
		Limit:     1,
	}
}

func (s *Server) listBriefingEditorOptions() []BriefingEditorOption {
	out := []BriefingEditorOption{}
	if s == nil || s.DB == nil {
		return out
	}
	docs, err := s.DB.ListDocs(topicEditorDocKind, false)
	if err != nil {
		return out
	}
	for _, d := range docs {
		var ed TopicEditorDoc
		if json.Unmarshal(d.Data, &ed) != nil {
			continue
		}
		if ed.ID == "" {
			ed.ID = d.ID
		}
		out = append(out, BriefingEditorOption{
			ID:       ed.ID,
			Name:     ed.Name,
			Platform: ed.Platform,
			Niche:    ed.Niche,
			Version:  maxInt(1, ed.Version),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

// GET /api/briefing/latest
func (s *Server) briefingLatest(w http.ResponseWriter, r *http.Request) (any, error) {
	var latestRun *BriefingRun
	if s.DB != nil {
		if rec, err := s.DB.GetLatestBriefingRun(); err == nil && rec != nil {
			latestRun = s.hydrateBriefingRun(rec)
		}
	}

	editors := s.listBriefingEditorOptions()
	editorNames := make(map[string]string, len(editors))
	for _, ed := range editors {
		editorNames[ed.ID] = ed.Name
	}

	recentRuns := []BriefingRunSummary{}
	if s.DB != nil {
		if recs, err := s.DB.ListBriefingRunSummaries(14); err == nil {
			for _, rec := range recs {
				sum := s.recordToBriefingSummary(rec)
				if sum.EditorName == "" && rec.EditorID != "" {
					sum.EditorName = editorNames[rec.EditorID]
				}
				recentRuns = append(recentRuns, sum)
			}
		}
	}

	return map[string]any{
		"ok":              true,
		"run":             latestRun,
		"recentRuns":      recentRuns,
		"profiles":        listBriefingProfileMetas(),
		"editors":         editors,
		"settings":        s.loadBriefingSettings(),
		"runningJob":      s.briefingRunningJob(),
		"hasLocalSources": s.hasAnyLocalBriefingSources(),
	}, nil
}

// GET /api/briefing/list?limit=14
func (s *Server) briefingList(w http.ResponseWriter, r *http.Request) (any, error) {
	limit := 14
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	runs := []BriefingRunSummary{}
	if s.DB != nil {
		recs, err := s.DB.ListBriefingRuns(limit)
		if err != nil {
			return nil, err
		}
		for _, rec := range recs {
			runs = append(runs, s.recordToBriefingSummary(rec))
		}
	}
	return map[string]any{
		"ok":   true,
		"runs": runs,
	}, nil
}

// GET /api/briefing/{id}
func (s *Server) briefingGet(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("请指定简报 ID")
	}
	if s.DB == nil {
		return nil, notFound("找不到简报记录")
	}
	rec, err := s.DB.GetBriefingRun(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, notFound("找不到指定的简报记录")
		}
		return nil, err
	}
	return map[string]any{
		"ok":  true,
		"run": s.hydrateBriefingRun(rec),
	}, nil
}

// POST /api/briefing/generate
func (s *Server) briefingGenerate(w http.ResponseWriter, r *http.Request) (any, error) {
	var req briefingGenerateRequest
	if r.Body != nil {
		if err := decode(r, &req); err != nil {
			// Allow empty body to fall back cleanly to saved settings.
			if !strings.Contains(strings.ToLower(err.Error()), "eof") {
				return nil, err
			}
		}
	}
	job, err := s.startBriefingJob(nil, req)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":         true,
		"runId":      job.RunID,
		"status":     "running",
		"runningJob": job,
	}, nil
}

// GET /api/briefing/settings
func (s *Server) briefingSettingsGet(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{
		"ok":       true,
		"settings": s.loadBriefingSettings(),
	}, nil
}

// PUT /api/briefing/settings
func (s *Server) briefingSettingsPut(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ProfileID        *string  `json:"profileId"`
		EditorID         *string  `json:"editorId"`
		WindowHours      *int     `json:"windowHours"`
		MaxItems         *int     `json:"maxItems"`
		MaxPerPlatform   *int     `json:"maxPerPlatform"`
		MinScore         *float64 `json:"minScore"`
		Sources          []string `json:"sources"`
		ModelRef         *string  `json:"modelRef"`
		AutoEnabled      *bool    `json:"autoEnabled"`
		AutoTime         *string  `json:"autoTime"`
		MaxNewScoreItems *int     `json:"maxNewScoreItems"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	cur := s.loadBriefingSettings()
	if body.ProfileID != nil {
		cur.ProfileID = *body.ProfileID
	}
	if body.EditorID != nil {
		cur.EditorID = *body.EditorID
	}
	if body.WindowHours != nil {
		cur.WindowHours = *body.WindowHours
	}
	if body.MaxItems != nil {
		cur.MaxItems = *body.MaxItems
	}
	if body.MaxPerPlatform != nil {
		cur.MaxPerPlatform = *body.MaxPerPlatform
	}
	if body.MinScore != nil {
		cur.MinScore = *body.MinScore
	}
	if body.Sources != nil {
		cur.Sources = body.Sources
	}
	if body.ModelRef != nil {
		cur.ModelRef = *body.ModelRef
	}
	if body.AutoEnabled != nil {
		cur.AutoEnabled = *body.AutoEnabled
	}
	if body.AutoTime != nil {
		cur.AutoTime = *body.AutoTime
	}
	if body.MaxNewScoreItems != nil {
		cur.MaxNewScoreItems = *body.MaxNewScoreItems
	}
	saved, err := s.saveBriefingSettings(cur)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":       true,
		"settings": saved,
	}, nil
}

// POST /api/briefing/{id}/export-article
func (s *Server) briefingExportArticle(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("请指定简报 ID")
	}
	if s.DB == nil {
		return nil, notFound("找不到简报记录")
	}
	rec, err := s.DB.GetBriefingRun(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, notFound("找不到指定的简报记录")
		}
		return nil, err
	}
	run := s.hydrateBriefingRun(rec)

	var body struct {
		ClusterID string `json:"clusterId"`
	}
	if r.Body != nil {
		if err := decode(r, &body); err != nil && !strings.Contains(strings.ToLower(err.Error()), "eof") {
			return nil, err
		}
	}

	dateKey := run.DateKey
	if len(dateKey) < 7 {
		dateKey = s.currentTime().Format("2006-01-02")
	}
	monthDir := dateKey[:7]

	var (
		title    string
		stem     string
		markdown string
	)
	clusterID := strings.TrimSpace(body.ClusterID)
	if clusterID == "" {
		title = fmt.Sprintf("%s 每日创作简报", dateKey)
		stem = fmt.Sprintf("%s-每日创作简报", dateKey)
		markdown = run.Markdown
		if strings.TrimSpace(markdown) == "" {
			markdown = renderBriefingMarkdown(run)
		}
	} else {
		var target *BriefingCluster
		for i := range run.Clusters {
			if run.Clusters[i].ID == clusterID {
				target = &run.Clusters[i]
				break
			}
		}
		if target == nil {
			return nil, notFound("在简报中找不到指定事件簇：" + clusterID)
		}
		title = target.Title
		safeTitle := sanitizeArticleImportFileName(firstNRunes(target.Title, 40))
		if safeTitle == "" {
			safeTitle = clusterID
		}
		stem = fmt.Sprintf("%s-%s", dateKey, safeTitle)
		markdown = renderBriefingClusterStarterMarkdown(run, *target)
	}

	dir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	buildRel := func(name string) string {
		return monthDir + "/" + name + ".md"
	}
	absPath, normRel, err := resolveVaultMarkdownPath(dir, buildRel(stem), true)
	if err != nil {
		return nil, err
	}
	if _, stErr := os.Stat(absPath); stErr == nil {
		for i := 2; i <= 99; i++ {
			candAbs, candRel, cErr := resolveVaultMarkdownPath(dir, buildRel(fmt.Sprintf("%s-%d", stem, i)), true)
			if cErr == nil {
				if _, e2 := os.Stat(candAbs); os.IsNotExist(e2) {
					absPath, normRel = candAbs, candRel
					break
				}
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(absPath, []byte(markdown), 0o644); err != nil {
		return nil, err
	}
	invalidateVaultLinkIndex(dir)

	return map[string]any{
		"ok":    true,
		"path":  normRel,
		"title": title,
	}, nil
}

// POST /api/briefing/feedback
func (s *Server) briefingFeedback(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ItemKey      string   `json:"itemKey"`
		Title        string   `json:"title"`
		Platform     string   `json:"platform"`
		Verdict      string   `json:"verdict"` // up | down | clear
		Tags         []string `json:"tags"`
		Reason       string   `json:"reason"`
		EditorID     string   `json:"editorId"`
		SyncToEditor bool     `json:"syncToEditor"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	itemKey := strings.TrimSpace(body.ItemKey)
	if itemKey == "" {
		return nil, bad("itemKey 不能为空")
	}
	verdict := strings.ToLower(strings.TrimSpace(body.Verdict))
	switch verdict {
	case "up", "down", "clear":
	default:
		return nil, bad("verdict 必须为 up、down 或 clear")
	}
	if s.DB == nil {
		return nil, bad("数据库未初始化")
	}
	if err := s.DB.SaveBriefingFeedback(store.BriefingFeedbackRecord{
		ItemKey:  itemKey,
		Title:    strings.TrimSpace(body.Title),
		Platform: strings.ToLower(strings.TrimSpace(body.Platform)),
		Verdict:  verdict,
		Tags:     body.Tags,
		Reason:   strings.TrimSpace(body.Reason),
	}); err != nil {
		return nil, err
	}

	if body.SyncToEditor && strings.TrimSpace(body.EditorID) != "" && (verdict == "up" || verdict == "down") {
		s.syncBriefingFeedbackToTopicEditor(
			strings.TrimSpace(body.EditorID),
			itemKey,
			strings.TrimSpace(body.Title),
			strings.ToLower(strings.TrimSpace(body.Platform)),
			verdict == "up",
			body.Tags,
			strings.TrimSpace(body.Reason),
		)
	}

	return map[string]any{
		"ok":      true,
		"itemKey": itemKey,
		"verdict": verdict,
	}, nil
}

func (s *Server) syncBriefingFeedbackToTopicEditor(editorID, itemKey, title, platform string, isPositive bool, tags []string, reason string) {
	if s == nil || s.DB == nil || editorID == "" {
		return
	}
	s.topicEditorMu.Lock()
	defer s.topicEditorMu.Unlock()

	ed, err := s.loadTopicEditor(editorID)
	if err != nil || ed == nil {
		return
	}
	existing := s.listTopicSamplesForEditor(editorID)
	for _, sm := range existing {
		if strings.TrimSpace(sm.SourceID) == itemKey {
			// Update polarity and editor counters if changed.
			if sm.IsPositive != isPositive {
				wasPositive := sm.IsPositive
				sm.IsPositive = isPositive
				sm.UserNote = firstStr(reason, sm.UserNote)
				if len(tags) > 0 {
					sm.ReasonTags = tags
				}
				if err := s.saveTopicSample(&sm); err == nil {
					if wasPositive {
						if ed.PositiveCount > 0 {
							ed.PositiveCount--
						}
						ed.NegativeCount++
					} else {
						if ed.NegativeCount > 0 {
							ed.NegativeCount--
						}
						ed.PositiveCount++
					}
					ed.FeedbackSinceCompile++
					_ = s.saveTopicEditor(ed)
				}
			}
			return
		}
	}
	sample := &TopicSampleDoc{
		ID:         "tsm_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
		EditorID:   editorID,
		IsPositive: isPositive,
		SourceType: "briefing",
		SourceID:   itemKey,
		Platform:   firstStr(platform, ed.Platform),
		Title:      firstStr(title, itemKey),
		ReasonTags: tags,
		UserNote:   reason,
	}
	if err := s.saveTopicSample(sample); err != nil {
		return
	}
	if isPositive {
		ed.PositiveCount++
	} else {
		ed.NegativeCount++
	}
	ed.FeedbackSinceCompile++
	_ = s.saveTopicEditor(ed)
}
