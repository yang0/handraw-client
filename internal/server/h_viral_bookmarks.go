package server

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/viral"
)

// ==================== Bookmark Sync Job Queue (#865) ====================

type BookmarkSyncJob struct {
	ID         string `json:"id"`
	Platform   string `json:"platform"` // xiaohongshu | x_article | bilibili | douyin
	MaxItems   int    `json:"maxItems"`
	Status     string `json:"status"` // queued | running | done | needs_login | error
	Percent    int    `json:"percent"`
	StageLabel string `json:"stageLabel,omitempty"`
	Added      int    `json:"added"`
	Merged     int    `json:"merged"`
	TotalSeen  int    `json:"totalSeen"`
	Error      string `json:"error,omitempty"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

type bookmarkSyncItemInput struct {
	Title       string         `json:"title"`
	Summary     string         `json:"summary,omitempty"`
	RawText     string         `json:"rawText,omitempty"`
	SourceURL   string         `json:"sourceUrl"`
	AuthorName  string         `json:"authorName,omitempty"`
	AuthorHandle string        `json:"authorHandle,omitempty"`
	CoverURL    string         `json:"coverUrl,omitempty"`
	Folder      string         `json:"folder,omitempty"`
	ContentType string         `json:"contentType,omitempty"`
	PublishedAt string         `json:"publishedAt,omitempty"`
	Tags        []string       `json:"tags,omitempty"`
	Metrics     viral.Metrics  `json:"metrics"`
}

var bookmarkSyncState = struct {
	mu      sync.Mutex
	jobs    []*BookmarkSyncJob
	byID    map[string]*BookmarkSyncJob
}{
	byID: map[string]*BookmarkSyncJob{},
}

func normalizeBookmarkPlatform(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "x", "twitter", "x_article":
		return viral.PlatformXArticle
	case "xhs", "xiaohongshu":
		return viral.PlatformXiaohongshu
	case "bili", "bilibili":
		return viral.PlatformBilibili
	case "dy", "douyin":
		return viral.PlatformDouyin
	default:
		return ""
	}
}

func (s *Server) snapshotBookmarkJobs() []BookmarkSyncJob {
	bookmarkSyncState.mu.Lock()
	defer bookmarkSyncState.mu.Unlock()
	out := make([]BookmarkSyncJob, 0, len(bookmarkSyncState.jobs))
	for _, j := range bookmarkSyncState.jobs {
		out = append(out, *j)
	}
	return out
}

// POST /api/viral/bookmarks/sync/start (#865)
func (s *Server) viralBookmarksSyncStart(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Platform string `json:"platform"`
		MaxItems int    `json:"maxItems"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	plat := normalizeBookmarkPlatform(body.Platform)
	if plat == "" {
		return nil, bad("暂仅支持同步小红书、X、B站、抖音四个平台的收藏夹")
	}
	maxItems := body.MaxItems
	if maxItems <= 0 {
		maxItems = 60
	} else if maxItems > 200 {
		maxItems = 200
	}
	now := time.Now().UTC().Format(time.RFC3339)

	bookmarkSyncState.mu.Lock()
	for _, old := range bookmarkSyncState.jobs {
		if old.Platform == plat && (old.Status == "queued" || old.Status == "running") {
			cp := *old
			bookmarkSyncState.mu.Unlock()
			return map[string]any{"ok": true, "job": cp, "reused": true}, nil
		}
	}
	job := &BookmarkSyncJob{
		ID:         jobs.NewID("bms"),
		Platform:   plat,
		MaxItems:   maxItems,
		Status:     "queued",
		Percent:    10,
		StageLabel: "已入队，等待 Chrome 灵感捕手接单…",
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	bookmarkSyncState.jobs = append([]*BookmarkSyncJob{job}, bookmarkSyncState.jobs...)
	if len(bookmarkSyncState.jobs) > 20 {
		dropped := bookmarkSyncState.jobs[20:]
		bookmarkSyncState.jobs = bookmarkSyncState.jobs[:20]
		for _, d := range dropped {
			delete(bookmarkSyncState.byID, d.ID)
		}
	}
	bookmarkSyncState.byID[job.ID] = job
	cp := *job
	bookmarkSyncState.mu.Unlock()

	s.Emit("viral:bookmark_sync", map[string]any{"action": "queued", "job": cp})
	workerOnline := false
	if rr := s.viralRadar(); rr != nil {
		workerOnline = rr.Stats().WorkerOnline
	}
	return map[string]any{"ok": true, "job": cp, "workerOnline": workerOnline}, nil
}

// GET /api/viral/bookmarks/sync/jobs (#865)
func (s *Server) viralBookmarksSyncJobs(_ http.ResponseWriter, _ *http.Request) (any, error) {
	workerOnline := false
	if rr := s.viralRadar(); rr != nil {
		workerOnline = rr.Stats().WorkerOnline
	}
	return map[string]any{
		"ok":           true,
		"jobs":         s.snapshotBookmarkJobs(),
		"workerOnline": workerOnline,
	}, nil
}

// GET /api/viral/bookmarks/worker/next (#865, clip-token auth)
func (s *Server) viralBookmarksWorkerNext(_ http.ResponseWriter, _ *http.Request) (any, error) {
	bookmarkSyncState.mu.Lock()
	defer bookmarkSyncState.mu.Unlock()
	for _, j := range bookmarkSyncState.jobs {
		if j.Status == "queued" {
			j.Status = "running"
			j.Percent = 20
			j.StageLabel = "Chrome 捕手正在打开收藏夹…"
			j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			cp := *j
			return map[string]any{"ok": true, "job": cp}, nil
		}
	}
	return map[string]any{"ok": true, "job": nil}, nil
}

// POST /api/viral/bookmarks/worker/progress (#865, clip-token auth)
func (s *Server) viralBookmarksWorkerProgress(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		JobID      string `json:"jobId"`
		Percent    int    `json:"percent"`
		StageLabel string `json:"stageLabel"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	bookmarkSyncState.mu.Lock()
	j := bookmarkSyncState.byID[strings.TrimSpace(body.JobID)]
	if j == nil {
		bookmarkSyncState.mu.Unlock()
		return map[string]any{"ok": false}, nil
	}
	if body.Percent > 0 {
		if body.Percent > 99 {
			body.Percent = 99
		}
		j.Percent = body.Percent
	}
	if strings.TrimSpace(body.StageLabel) != "" {
		j.StageLabel = strings.TrimSpace(body.StageLabel)
	}
	j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	cp := *j
	bookmarkSyncState.mu.Unlock()

	s.Emit("viral:bookmark_sync", map[string]any{"action": "progress", "job": cp})
	return map[string]any{"ok": true, "job": cp}, nil
}

// POST /api/viral/bookmarks/worker/report (#865, clip-token auth)
func (s *Server) viralBookmarksWorkerReport(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		JobID  string                  `json:"jobId"`
		Status string                  `json:"status"` // ok | needs_login | error
		Error  string                  `json:"error,omitempty"`
		Items  []bookmarkSyncItemInput `json:"items,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	bookmarkSyncState.mu.Lock()
	j := bookmarkSyncState.byID[strings.TrimSpace(body.JobID)]
	if j == nil {
		bookmarkSyncState.mu.Unlock()
		return nil, notFound("收藏夹同步任务不存在")
	}
	plat := j.Platform
	bookmarkSyncState.mu.Unlock()

	now := time.Now().UTC().Format(time.RFC3339)
	added, merged := 0, 0
	if body.Status == "ok" && len(body.Items) > 0 {
		existing := s.loadAllViralItems()
		byCK := map[string]viral.Item{}
		for _, it := range existing {
			if it.CanonicalKey != "" {
				byCK[it.CanonicalKey] = it
			}
		}
		for _, raw := range body.Items {
			srcURL := viral.PreserveAccessURL(plat, strings.TrimSpace(raw.SourceURL))
			title := strings.TrimSpace(raw.Title)
			if srcURL == "" && title == "" {
				continue
			}
			ck := viral.CanonicalKeyFor(plat, srcURL, "")
			if ck != "" {
				if prev, ok := byCK[ck]; ok {
					changed := false
					if prev.Folder == "" && strings.TrimSpace(raw.Folder) != "" {
						prev.Folder = strings.TrimSpace(raw.Folder)
						changed = true
					}
					if prev.CoverURL == "" && strings.TrimSpace(raw.CoverURL) != "" {
						prev.CoverURL = strings.TrimSpace(raw.CoverURL)
						changed = true
					}
					if raw.Metrics.Likes > prev.Metrics.Likes {
						prev.Metrics.Likes = raw.Metrics.Likes
						changed = true
					}
					if raw.Metrics.Collects > prev.Metrics.Collects {
						prev.Metrics.Collects = raw.Metrics.Collects
						changed = true
					}
					if changed {
						prev.UpdatedAt = now
						_, _ = s.saveViralItem(prev)
					}
					merged++
					continue
				}
			}
			if title == "" {
				title = firstNRunes(strings.TrimSpace(raw.Summary), 48)
			}
			if title == "" {
				title = "平台收藏内容"
			}
			it := viral.Item{
				Schema:       viral.SchemaItem,
				ID:           jobs.NewID("vh"),
				CanonicalKey: ck,
				Platform:     plat,
				ContentType:  viral.InferContentType(plat, raw.ContentType),
				Title:        title,
				Summary:      strings.TrimSpace(raw.Summary),
				RawText:      strings.TrimSpace(raw.RawText),
				SourceURL:    srcURL,
				AuthorName:   strings.TrimSpace(raw.AuthorName),
				AuthorHandle: strings.TrimSpace(raw.AuthorHandle),
				CoverURL:     strings.TrimSpace(raw.CoverURL),
				Folder:       strings.TrimSpace(raw.Folder),
				Tags:         raw.Tags,
				PublishedAt:  strings.TrimSpace(raw.PublishedAt),
				CapturedAt:   now,
				UpdatedAt:    now,
				IngestMode:   "bookmark_sync",
				Metrics:      raw.Metrics,
			}
			if saved, err := s.saveViralItem(it); err == nil {
				if saved.CanonicalKey != "" {
					byCK[saved.CanonicalKey] = saved
				}
				added++
			}
		}
	}

	bookmarkSyncState.mu.Lock()
	j.TotalSeen = len(body.Items)
	j.Added = added
	j.Merged = merged
	j.Percent = 100
	j.UpdatedAt = now
	switch strings.ToLower(strings.TrimSpace(body.Status)) {
	case "needs_login":
		j.Status = "needs_login"
		j.Error = firstStr(strings.TrimSpace(body.Error), "请先在 Chrome 中登录该平台后再同步收藏夹")
		j.StageLabel = j.Error
	case "ok":
		j.Status = "done"
		j.Error = ""
		j.StageLabel = fmt.Sprintf("同步完成 · 新增 %d 条，已存在 %d 条", added, merged)
	default:
		j.Status = "error"
		j.Error = firstStr(strings.TrimSpace(body.Error), "同步失败，请确认 Chrome 扩展已刷新到最新版本")
		j.StageLabel = j.Error
	}
	cp := *j
	bookmarkSyncState.mu.Unlock()

	s.Emit("viral:bookmark_sync", map[string]any{"action": "done", "job": cp})
	return map[string]any{"ok": true, "job": cp}, nil
}

// ==================== AI Batch Organize (Dry-Run + Apply) (#865) ====================

type vaultOrganizePatch struct {
	ID           string   `json:"id"`
	Title        string   `json:"title,omitempty"`
	Folder       string   `json:"folder"`
	StructureTag string   `json:"structureTag,omitempty"`
	ReuseSummary string   `json:"reuseSummary,omitempty"`
	Tags         []string `json:"tags,omitempty"`
}

type vaultOrganizeCluster struct {
	Name    string   `json:"name"`
	Summary string   `json:"summary,omitempty"`
	ItemIDs []string `json:"itemIds"`
}

// POST /api/viral/ai-organize (#865)
func (s *Server) viralAIOrganize(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Scope    string               `json:"scope"` // unorganized | all
		Apply    bool                 `json:"apply"`
		ModelRef string               `json:"modelRef"`
		Patches  []vaultOrganizePatch `json:"patches"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	if body.Apply && len(body.Patches) > 0 {
		applied := 0
		now := time.Now().UTC().Format(time.RFC3339)
		for _, p := range body.Patches {
			id := strings.TrimSpace(p.ID)
			if id == "" {
				continue
			}
			doc, err := s.DB.GetDoc(viralDocKind, id)
			if err != nil {
				continue
			}
			it, ok := decodeViralItem(doc)
			if !ok {
				continue
			}
			if f := strings.TrimSpace(p.Folder); f != "" {
				it.Folder = f
			}
			if st := strings.TrimSpace(p.StructureTag); st != "" {
				it.StructureTag = st
			}
			if rs := strings.TrimSpace(p.ReuseSummary); rs != "" {
				it.ReuseSummary = rs
			}
			if len(p.Tags) > 0 {
				seen := map[string]bool{}
				var merged []string
				for _, t := range append(it.Tags, p.Tags...) {
					t = strings.TrimSpace(t)
					if t == "" || seen[strings.ToLower(t)] {
						continue
					}
					seen[strings.ToLower(t)] = true
					merged = append(merged, t)
					if len(merged) >= 8 {
						break
					}
				}
				it.Tags = merged
			}
			it.UpdatedAt = now
			if _, err := s.saveViralItem(it); err == nil {
				applied++
			}
		}
		return map[string]any{"ok": true, "applied": applied}, nil
	}

	all := s.loadAllViralItems()
	var targets []viral.Item
	onlyUnorg := strings.ToLower(strings.TrimSpace(body.Scope)) != "all"
	for _, it := range all {
		if onlyUnorg && strings.TrimSpace(it.Folder) != "" && strings.TrimSpace(it.ReuseSummary) != "" {
			continue
		}
		targets = append(targets, it)
		if len(targets) >= 60 {
			break
		}
	}
	if len(targets) == 0 {
		return nil, bad("所有收藏都已整理完成，如需重排可选择「重新整理全部」")
	}

	const batchSize = 20
	titleByID := map[string]string{}
	for _, it := range targets {
		titleByID[it.ID] = it.Title
	}
	var allPatches []vaultOrganizePatch
	clusterMap := map[string]*vaultOrganizeCluster{}
	var existingFolders []string
	seenFolder := map[string]bool{}
	for _, it := range all {
		f := strings.TrimSpace(it.Folder)
		if f != "" && !seenFolder[f] {
			seenFolder[f] = true
			existingFolders = append(existingFolders, f)
		}
	}

	for start := 0; start < len(targets); start += batchSize {
		end := min(len(targets), start+batchSize)
		batch := targets[start:end]
		var buf strings.Builder
		buf.WriteString("你是爆款收藏夹整理顾问。请为以下收藏逐条归入 3–6 个清晰的中文专题文件夹（尽量复用已有文件夹，避免碎片化），并标注一个简洁结构标签（如 钩子/对比/清单/教程/故事/商业拆解/视觉参考）和一句话可复用价值。\n")
		if len(existingFolders) > 0 {
			buf.WriteString("【已有专题】" + strings.Join(existingFolders, "、") + "\n")
		}
		buf.WriteString("严格只输出一个 JSON 对象，不要 Markdown 代码块：\n")
		buf.WriteString(`{"clusters":[{"name":"专题名","summary":"本专题共性价值","itemIds":["id"]}],"items":[{"id":"id","folder":"专题名","structureTag":"对比","reuseSummary":"一句话说明怎么复用","tags":["标签1","标签2"]}]}` + "\n\n")
		for _, it := range batch {
			snippet := firstNRunes(firstStr(it.Summary, it.RawText), 90)
			if it.Transcript != nil && strings.TrimSpace(it.Transcript.Hook) != "" {
				snippet = firstStr(snippet, firstNRunes(it.Transcript.Hook, 70))
			}
			buf.WriteString(fmt.Sprintf("- id=%s | 平台=%s | 标题=%s | 摘要=%s\n", it.ID, it.Platform, firstNRunes(it.Title, 52), snippet))
		}
		chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(body.ModelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     "你是爆款收藏夹分类与价值提炼助手。严格只输出 JSON 对象。",
			Messages:   []providers.ChatMessage{{Role: "user", Content: buf.String()}},
			JSONMode:   true,
		})
		if err != nil {
			if len(allPatches) == 0 {
				return nil, bad("AI 整理收藏夹失败：" + err.Error())
			}
			break
		}
		var parsed struct {
			Clusters []vaultOrganizeCluster `json:"clusters"`
			Items    []vaultOrganizePatch   `json:"items"`
		}
		if err := unmarshalLooseJSON(strings.TrimSpace(asString(chatRes["text"])), &parsed); err != nil {
			if len(allPatches) == 0 {
				return nil, bad("AI 返回的整理方案解析失败，请重试")
			}
			break
		}
		for _, it := range parsed.Items {
			id := strings.TrimSpace(it.ID)
			if _, ok := titleByID[id]; !ok {
				continue
			}
			f := firstStr(strings.TrimSpace(it.Folder), "综合灵感")
			if !seenFolder[f] {
				seenFolder[f] = true
				existingFolders = append(existingFolders, f)
			}
			allPatches = append(allPatches, vaultOrganizePatch{
				ID:           id,
				Title:        titleByID[id],
				Folder:       f,
				StructureTag: strings.TrimSpace(it.StructureTag),
				ReuseSummary: strings.TrimSpace(it.ReuseSummary),
				Tags:         it.Tags,
			})
			c := clusterMap[f]
			if c == nil {
				c = &vaultOrganizeCluster{Name: f}
				clusterMap[f] = c
			}
			c.ItemIDs = append(c.ItemIDs, id)
		}
		for _, cl := range parsed.Clusters {
			if c := clusterMap[strings.TrimSpace(cl.Name)]; c != nil && c.Summary == "" {
				c.Summary = strings.TrimSpace(cl.Summary)
			}
		}
	}

	clusters := make([]vaultOrganizeCluster, 0, len(clusterMap))
	for _, c := range clusterMap {
		clusters = append(clusters, *c)
	}
	sort.Slice(clusters, func(i, j int) bool {
		if len(clusters[i].ItemIDs) != len(clusters[j].ItemIDs) {
			return len(clusters[i].ItemIDs) > len(clusters[j].ItemIDs)
		}
		return clusters[i].Name < clusters[j].Name
	})

	return map[string]any{
		"ok":       true,
		"scanned":  len(targets),
		"clusters": clusters,
		"patches":  allPatches,
	}, nil
}

// ==================== Multi-Item Synthesis (#865) ====================

// POST /api/viral/synthesize (#865)
func (s *Server) viralSynthesize(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ItemIDs  []string `json:"itemIds"`
		Target   string   `json:"target"` // topic | article | xhs_series
		Goal     string   `json:"goal"`
		ModelRef string   `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.ItemIDs) == 0 {
		return nil, bad("请至少选择 1 条收藏进行融合二创")
	}
	var picked []viral.Item
	seen := map[string]bool{}
	for _, rawID := range body.ItemIDs {
		id := strings.TrimSpace(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		doc, err := s.DB.GetDoc(viralDocKind, id)
		if err != nil {
			continue
		}
		if it, ok := decodeViralItem(doc); ok {
			picked = append(picked, it)
		}
		if len(picked) >= 12 {
			break
		}
	}
	if len(picked) == 0 {
		return nil, bad("未找到有效的收藏条目")
	}

	target := strings.ToLower(strings.TrimSpace(body.Target))
	if target == "" {
		target = "topic"
	}
	targetDesc := map[string]string{
		"topic":      "爆款原创选题方案（供选题主编继续深化）",
		"article":    "深度长文大纲与开头草稿（供文章工作台直接开写）",
		"xhs_series": "小红书 5-7 页系列图文套图规划（封面+每页核心观点）",
	}[target]
	if targetDesc == "" {
		targetDesc = "爆款原创选题方案"
	}

	var buf strings.Builder
	buf.WriteString(fmt.Sprintf("【目标产出】%s\n", targetDesc))
	if g := strings.TrimSpace(body.Goal); g != "" {
		buf.WriteString("【用户补充要求】" + g + "\n")
	}
	buf.WriteString(fmt.Sprintf("\n【待融合的 %d 条收藏素材】\n", len(picked)))
	sourceIDs := make([]string, 0, len(picked))
	for i, it := range picked {
		sourceIDs = append(sourceIDs, it.ID)
		buf.WriteString(fmt.Sprintf("\n素材#%d [%s] 《%s》\n", i+1, it.Platform, it.Title))
		if it.Summary != "" {
			buf.WriteString("摘要：" + firstNRunes(it.Summary, 180) + "\n")
		}
		if it.ReuseSummary != "" {
			buf.WriteString("可复用点：" + it.ReuseSummary + "\n")
		}
		if it.Analysis != nil {
			if it.Analysis.HookFormula != "" {
				buf.WriteString("钩子公式：" + it.Analysis.HookFormula + "\n")
			}
			if it.Analysis.CommentInsights != nil && len(it.Analysis.CommentInsights.Angles) > 0 {
				buf.WriteString("热评延伸切角：" + strings.Join(it.Analysis.CommentInsights.Angles, " / ") + "\n")
			}
		}
		if it.Transcript != nil {
			if it.Transcript.Hook != "" {
				buf.WriteString("口播钩子：" + firstNRunes(it.Transcript.Hook, 120) + "\n")
			} else if it.Transcript.CleanScript != "" {
				buf.WriteString("口播片段：" + firstNRunes(it.Transcript.CleanScript, 180) + "\n")
			}
		}
		if len(it.TopComments) > 0 {
			cm := extractCommentSnippets(it.TopComments, 3)
			if len(cm) > 0 {
				buf.WriteString("高赞热评：" + strings.Join(cm, " | ") + "\n")
			}
		}
	}

	sys := `你是擅长跨平台爆款融合的内容总编。请把用户提供的多条收藏素材提炼出共性痛点与互补观点，**禁止简单拼接或抄袭原文**，融合成一条全新的原创内容方案。
严格只输出一个 JSON 对象，不要 Markdown 代码块：
{
  "title": "全新的主标题（有反差与点击欲）",
  "subtitle": "副标题/一句话价值承诺",
  "hook": "开头 3 秒或前两段强钩子",
  "synthesisNote": "说明你如何把这几条旧藏串起来产生了什么新观点",
  "angles": ["可衍生切角1", "可衍生切角2"],
  "outline": ["第1部分/页：要点", "第2部分/页：要点", "第3部分/页：要点"],
  "draftMarkdown": "完整的 Markdown 初稿/大纲（可直接导入文章编辑器）",
  "visualPlan": "封面或系列配图的视觉构图建议"
}`

	chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: buf.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, bad("AI 融合二创失败：" + err.Error())
	}

	var parsed struct {
		Title         string   `json:"title"`
		Subtitle      string   `json:"subtitle"`
		Hook          string   `json:"hook"`
		SynthesisNote string   `json:"synthesisNote"`
		Angles        []string `json:"angles"`
		Outline       []string `json:"outline"`
		DraftMarkdown string   `json:"draftMarkdown"`
		VisualPlan    string   `json:"visualPlan"`
	}
	if err := unmarshalLooseJSON(strings.TrimSpace(asString(chatRes["text"])), &parsed); err != nil {
		return nil, bad("AI 返回的融合方案解析失败，请重试")
	}
	return map[string]any{
		"ok":            true,
		"target":        target,
		"title":         strings.TrimSpace(parsed.Title),
		"subtitle":      strings.TrimSpace(parsed.Subtitle),
		"hook":          strings.TrimSpace(parsed.Hook),
		"synthesisNote": strings.TrimSpace(parsed.SynthesisNote),
		"angles":        parsed.Angles,
		"outline":       parsed.Outline,
		"draftMarkdown": strings.TrimSpace(parsed.DraftMarkdown),
		"visualPlan":    strings.TrimSpace(parsed.VisualPlan),
		"sourceIds":     sourceIDs,
	}, nil
}

// ==================== Daily Resurface (#865) ====================

// GET /api/viral/resurface?limit=3 (#865)
func (s *Server) viralResurface(_ http.ResponseWriter, r *http.Request) (any, error) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 10 {
		limit = 3
	}
	all := s.loadAllViralItems()
	dayKey := time.Now().Format("2006-01-02")

	var candidates []viral.Item
	digested, reused := 0, 0
	for _, it := range all {
		ds := strings.ToLower(strings.TrimSpace(it.DigestStatus))
		hasAna := it.Analysis != nil && (it.Analysis.HookFormula != "" || it.Analysis.WhyItWorked != "")
		if ds == "reused" || len(it.UsedInRefs) > 0 {
			reused++
			digested++
			continue
		}
		if ds == "archived" {
			digested++
			continue
		}
		if ds == "evergreen" || hasAna || strings.TrimSpace(it.ReuseSummary) != "" {
			digested++
		}
		if ds == "evergreen" {
			continue
		}
		candidates = append(candidates, it)
	}

	sort.Slice(candidates, func(i, j int) bool {
		// Deterministic daily shuffle weighted by sleeping age & richness (transcript/comments).
		score := func(it viral.Item) uint64 {
			h := fnv.New64a()
			_, _ = h.Write([]byte(dayKey + ":" + it.ID))
			base := h.Sum64() % 1000
			if it.Transcript != nil && it.Transcript.RawText != "" {
				base += 180
			}
			if len(it.TopComments) > 0 {
				base += 120
			}
			if it.Analysis == nil {
				base += 90
			}
			if t, err := time.Parse(time.RFC3339, it.CapturedAt); err == nil {
				if time.Since(t) >= 3*24*time.Hour {
					base += 150
				}
			}
			return base
		}
		return score(candidates[i]) > score(candidates[j])
	})

	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return map[string]any{
		"ok":    true,
		"date":  dayKey,
		"items": candidates,
		"stats": map[string]int{
			"total":    len(all),
			"digested": digested,
			"reused":   reused,
			"sleeping": len(all) - digested,
		},
	}, nil
}

// ==================== Cross-Page Contextual Recall (#865) ====================

var viralRecallStopTokens = map[string]bool{
	"一只": true, "一个": true, "一种": true, "一张": true, "一条": true, "一篇": true, "一套": true,
	"一些": true, "一下": true, "一起": true, "一直": true, "一样": true, "一般": true, "一定": true,
	"怎么": true, "如何": true, "什么": true, "为什么": true, "可以": true, "关于": true, "这个": true,
	"那个": true, "我们": true, "你们": true, "他们": true, "我的": true, "你的": true, "自己": true,
	"参考": true, "灵感": true, "内容": true, "作品": true, "图片": true, "文章": true, "视频": true,
	"教程": true, "指南": true, "方法": true, "分享": true, "真的": true, "非常": true, "特别": true,
}

func stripRecallReferenceNoise(q string) string {
	s := strings.TrimSpace(q)
	for _, marker := range []string{"（参考灵感：", "(参考灵感:", "（参考结构：", "(参考结构:"} {
		if idx := strings.Index(s, marker); idx >= 0 {
			s = strings.TrimSpace(s[:idx])
		}
	}
	return s
}

// GET /api/viral/recall?q=...&limit=4&requireSubstance=1 (#865, #874)
func (s *Server) viralRecall(_ http.ResponseWriter, r *http.Request) (any, error) {
	q := stripRecallReferenceNoise(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 8 {
		limit = 4
	}
	requireSubstance := r.URL.Query().Get("requireSubstance") == "1" || strings.EqualFold(r.URL.Query().Get("requireSubstance"), "true")
	qRunes := []rune(q)
	if len(qRunes) < 2 {
		return map[string]any{"ok": true, "hits": []any{}}, nil
	}

	// Build lightweight token list: whitespace words + overlapping non-stopword CJK bigrams.
	qLow := strings.ToLower(q)
	tokenSet := map[string]bool{}
	for _, w := range strings.Fields(qLow) {
		if len([]rune(w)) >= 2 && !viralRecallStopTokens[w] {
			tokenSet[w] = true
		}
	}
	runes := []rune(qLow)
	for i := 0; i+1 < len(runes); i++ {
		if isCJKRune(runes[i]) && isCJKRune(runes[i+1]) {
			bg := string(runes[i : i+2])
			if !viralRecallStopTokens[bg] {
				tokenSet[bg] = true
			}
		}
	}
	isShortQuery := len(qRunes) <= 4
	if len(tokenSet) == 0 && !viralRecallStopTokens[qLow] {
		tokenSet[qLow] = true
	}

	type recallHit struct {
		ID                string `json:"id"`
		Title             string `json:"title"`
		Platform          string `json:"platform"`
		Folder            string `json:"folder,omitempty"`
		StructureTag      string `json:"structureTag,omitempty"`
		ReuseSummary      string `json:"reuseSummary,omitempty"`
		HookFormula       string `json:"hookFormula,omitempty"`
		MatchReason       string `json:"matchReason,omitempty"`
		TranscriptSnippet string `json:"transcriptSnippet,omitempty"`
		StartMs           int    `json:"startMs,omitempty"`
		CoverPath         string `json:"coverPath,omitempty"`
		CoverURL          string `json:"coverUrl,omitempty"`
		Score             int    `json:"score"`
	}

	all := s.loadAllViralItems()
	var hits []recallHit
	for _, it := range all {
		if strings.ToLower(strings.TrimSpace(it.DigestStatus)) == "archived" {
			continue
		}
		titleLow := strings.ToLower(it.Title)
		metaLow := strings.ToLower(it.Folder + " " + strings.Join(it.Tags, " ") + " " + it.ReuseSummary + " " + it.StructureTag)
		bodyLow := strings.ToLower(it.Summary + " " + it.RawText)
		trLow := ""
		if it.Transcript != nil {
			trLow = strings.ToLower(it.Transcript.CleanScript + " " + it.Transcript.RawText + " " + it.Transcript.Hook)
		}
		cmLow := ""
		if len(it.TopComments) > 0 {
			var cb strings.Builder
			for _, c := range it.TopComments {
				cb.WriteString(" ")
				cb.WriteString(c.Content)
			}
			cmLow = strings.ToLower(cb.String())
		}

		score := 0
		exactFullHit := false
		var reasons []string
		hitTitle, hitMeta, hitTr, hitCm := false, false, false, false
		if strings.Contains(titleLow, qLow) {
			score += 20
			hitTitle = true
			exactFullHit = true
		} else if strings.Contains(metaLow, qLow) || (trLow != "" && strings.Contains(trLow, qLow)) {
			score += 14
			exactFullHit = true
			if strings.Contains(metaLow, qLow) {
				hitMeta = true
			}
			if trLow != "" && strings.Contains(trLow, qLow) {
				hitTr = true
			}
		}
		var bestTrTok string
		for tok := range tokenSet {
			if strings.Contains(titleLow, tok) {
				score += 6
				hitTitle = true
			}
			if strings.Contains(metaLow, tok) {
				score += 5
				hitMeta = true
			}
			if strings.Contains(bodyLow, tok) {
				score += 3
			}
			if trLow != "" && strings.Contains(trLow, tok) {
				score += 5
				hitTr = true
				if len(tok) > len(bestTrTok) {
					bestTrTok = tok
				}
			}
			if cmLow != "" && strings.Contains(cmLow, tok) {
				score += 2
				hitCm = true
			}
		}
		minScore := 5
		if isShortQuery && !exactFullHit {
			minScore = 8
		}
		if score < minScore {
			continue
		}
		if hitTitle {
			reasons = append(reasons, "标题命中")
		}
		if hitMeta {
			reasons = append(reasons, "专题/标签")
		}
		if hitTr {
			reasons = append(reasons, "口播金句")
		}
		if hitCm {
			reasons = append(reasons, "热评信号")
		}
		hookFormula := ""
		if it.Analysis != nil {
			hookFormula = strings.TrimSpace(it.Analysis.HookFormula)
		}
		trSnip := ""
		startMs := 0
		if hitTr && it.Transcript != nil && bestTrTok != "" {
			if tm := findTranscriptMatch(it.Transcript, bestTrTok); tm != nil {
				trSnip = strings.TrimSpace(tm.Snippet)
				startMs = tm.StartMs
			}
		}
		hasSubstance := strings.TrimSpace(it.StructureTag) != "" ||
			strings.TrimSpace(it.ReuseSummary) != "" ||
			hookFormula != "" ||
			trSnip != ""
		if requireSubstance && !hasSubstance {
			continue
		}
		hits = append(hits, recallHit{
			ID:                it.ID,
			Title:             it.Title,
			Platform:          it.Platform,
			Folder:            it.Folder,
			StructureTag:      it.StructureTag,
			ReuseSummary:      it.ReuseSummary,
			HookFormula:       hookFormula,
			MatchReason:       strings.Join(reasons, " · "),
			TranscriptSnippet: trSnip,
			StartMs:           startMs,
			CoverPath:         it.CoverPath,
			CoverURL:          it.CoverURL,
			Score:             score,
		})
	}

	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].Score > hits[j].Score
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return map[string]any{"ok": true, "hits": hits}, nil
}
