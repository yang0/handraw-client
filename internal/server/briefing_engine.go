package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	briefingSettingsKVKey    = "briefing_settings"
	briefingMaxCandidates    = 80
	briefingScoreBatchSize   = 10
	briefingLLMStageTimeout  = 90 * time.Second
	briefingSchedulerTick    = time.Minute
)

type briefingGenerateRequest struct {
	ProfileID      string   `json:"profileId"`
	EditorID       *string  `json:"editorId"`
	WindowHours    int      `json:"windowHours"`
	MaxItems       int      `json:"maxItems"`
	MaxPerPlatform *int     `json:"maxPerPlatform"`
	MinScore       *float64 `json:"minScore"`
	Sources        []string `json:"sources"`
	ModelRef       string   `json:"modelRef"`
	ForceRescore   bool     `json:"forceRescore"`
	AutoScheduled  bool     `json:"-"`
}

func (s *Server) currentTime() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *Server) loadBriefingSettings() BriefingSettings {
	def := defaultBriefingSettings()
	if s == nil || s.DB == nil {
		return def
	}
	// Pre-populate defaults so omitted JSON keys inherit defaults while explicit 0 values
	// (e.g. maxPerPlatform: 0 "不限制", minScore: 0) are preserved faithfully (#929).
	saved := defaultBriefingSettings()
	if err := s.DB.GetKV(briefingSettingsKVKey, &saved); err != nil {
		return def
	}
	return normalizeBriefingSettings(saved)
}

func (s *Server) saveBriefingSettings(in BriefingSettings) (BriefingSettings, error) {
	norm := normalizeBriefingSettings(in)
	if s == nil || s.DB == nil {
		return norm, errors.New("database unavailable")
	}
	if err := s.DB.SetKV(briefingSettingsKVKey, norm); err != nil {
		return norm, err
	}
	return norm, nil
}

func (s *Server) briefingRunningJob() *BriefingJobProgress {
	if s == nil {
		return nil
	}
	s.briefingMu.Lock()
	defer s.briefingMu.Unlock()
	if s.briefingJob == nil {
		return nil
	}
	cp := *s.briefingJob
	return &cp
}

func (s *Server) setBriefingJobProgress(p BriefingJobProgress) {
	if s == nil {
		return
	}
	s.briefingMu.Lock()
	if p.Type == "done" || p.Type == "error" {
		s.briefingJob = nil
	} else {
		cp := p
		s.briefingJob = &cp
	}
	s.briefingMu.Unlock()
	s.Emit("briefing", p)
}

func newBriefingRunID(now time.Time) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("brf_%s_%s", now.Format("20060102"), hex.EncodeToString(b))
}

func windowHoursToTimeRange(hours int) string {
	switch {
	case hours <= 24:
		return "24h"
	case hours <= 72:
		return "3d"
	case hours <= 168:
		return "7d"
	default:
		return "30d"
	}
}

func computeBriefingItemKey(cand TopicCandidateInput, canonURL string) string {
	if canonURL != "" {
		sum := sha256.Sum256([]byte("url:" + canonURL))
		return "u_" + hex.EncodeToString(sum[:12])
	}
	src := strings.ToLower(strings.TrimSpace(cand.SourceType))
	if src == "" {
		src = "local"
	}
	if id := strings.TrimSpace(cand.ID); id != "" {
		return src + ":" + id
	}
	sum := sha256.Sum256([]byte(src + "|" + strings.ToLower(strings.TrimSpace(cand.Platform)) + "|" + strings.TrimSpace(cand.Title)))
	return src + "_" + hex.EncodeToString(sum[:12])
}

func computeBriefingContentHash(cand TopicCandidateInput) string {
	h := sha256.New()
	_, _ = h.Write([]byte(strings.TrimSpace(cand.Title)))
	_, _ = h.Write([]byte("\n"))
	_, _ = h.Write([]byte(strings.TrimSpace(cand.Summary)))
	_, _ = h.Write([]byte("\n"))
	_, _ = h.Write([]byte(strings.TrimSpace(cand.FullText)))
	_, _ = h.Write([]byte("\n"))
	_, _ = h.Write([]byte(strings.TrimSpace(cand.Transcript)))
	_, _ = h.Write([]byte("\n"))
	_, _ = h.Write([]byte(strings.Join(cand.TopComments, "\n")))
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func (s *Server) briefingCallChat(ctx context.Context, req hostChatRequest) (map[string]any, error) {
	if s.briefingChatFn != nil {
		return s.briefingChatFn(ctx, req)
	}
	return s.executeHostChatWithJSONFallback(ctx, req)
}

func (s *Server) hasTextModelAvailable(modelRef string) bool {
	if s == nil {
		return false
	}
	if s.briefingChatFn != nil {
		return true
	}
	if s.Site != nil && s.Site.LoggedIn() {
		return true
	}
	st := settings.Get()
	for _, prov := range st.Providers {
		if prov.Enabled && len(prov.TextModels()) > 0 {
			return true
		}
	}
	for _, hs := range harnesses.Discover(st.Harnesses) {
		if hs.Available {
			return true
		}
	}
	return false
}

var (
	briefingSrcCacheMu  sync.Mutex
	briefingSrcCacheMap = map[*store.DB]struct {
		val bool
		at  time.Time
	}{}
)

func (s *Server) hasAnyLocalBriefingSources() bool {
	if s == nil {
		return false
	}
	now := s.currentTime()
	if s.DB != nil {
		briefingSrcCacheMu.Lock()
		if entry, ok := briefingSrcCacheMap[s.DB]; ok {
			age := now.Sub(entry.at)
			if age >= 0 && age < 30*time.Second {
				briefingSrcCacheMu.Unlock()
				return entry.val
			}
		}
		briefingSrcCacheMu.Unlock()
	}
	found := false
	if s.DB != nil {
		if ok, err := s.DB.HasActiveDocKind("viral_radar_post"); err == nil && ok {
			found = true
		}
		if !found {
			if ok, err := s.DB.HasActiveDocKind(viralDocKind); err == nil && ok {
				found = true
			}
		}
		if !found {
			if ok, err := s.DB.HasAnyViralArchiveVersion(); err == nil && ok {
				found = true
			}
		}
	}
	if s.DB != nil {
		briefingSrcCacheMu.Lock()
		briefingSrcCacheMap[s.DB] = struct {
			val bool
			at  time.Time
		}{val: found, at: now}
		briefingSrcCacheMu.Unlock()
	}
	return found
}

// collectBriefingCandidates pulls candidates via collectLocalTopicPoolWithOpts over windowHours,
// normalizes and caps them at maxCandidates (80), then deduplicates exact URL/CanonicalKey duplicates.
func (s *Server) collectBriefingCandidates(sources []string, windowHours int) (fetchedTotal int, deduped []briefingCandidate) {
	if len(sources) == 0 {
		sources = []string{"radar", "vault"}
	}
	if windowHours <= 0 {
		windowHours = 24
	}
	tr := windowHoursToTimeRange(windowHours)
	pool := s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        sources,
		TimeRange:      tr,
		LimitPerSource: 50,
		PreferComments: true,
	})
	rawItems := pool.Items
	if len(rawItems) == 0 {
		return 0, []briefingCandidate{}
	}

	// Enforce exact windowHours cutoff cleanly.
	now := s.currentTime().UTC()
	cutoff := now.Add(-time.Duration(windowHours) * time.Hour)
	filtered := make([]TopicCandidateInput, 0, len(rawItems))
	for _, it := range rawItems {
		if ts, ok := parseTopicPublishedTime(it.PublishedAt); ok {
			if ts.UTC().Before(cutoff) {
				continue
			}
		}
		filtered = append(filtered, it)
	}
	if len(filtered) > briefingMaxCandidates {
		filtered = balanceTopicCandidatesBySource(filtered, briefingMaxCandidates)
	}

	cands := make([]briefingCandidate, 0, len(filtered))
	for _, it := range filtered {
		canonURL := canonicalizeBriefingURL(it.SourceURL)
		srcKind := strings.ToLower(strings.TrimSpace(it.SourceType))
		switch srcKind {
		case "self", "radar":
			srcKind = "radar"
		case "vault":
			srcKind = "vault"
		case "archive":
			srcKind = "archive"
		default:
			srcKind = firstStr(srcKind, "radar")
		}
		pubTime, _ := parseTopicPublishedTime(it.PublishedAt)
		cands = append(cands, briefingCandidate{
			ItemKey:       computeBriefingItemKey(it, canonURL),
			ContentHash:   computeBriefingContentHash(it),
			SourceKind:    srcKind,
			SourceID:      strings.TrimSpace(it.ID),
			Title:         strings.TrimSpace(it.Title),
			Summary:       strings.TrimSpace(it.Summary),
			FullText:      strings.TrimSpace(it.FullText),
			Transcript:    strings.TrimSpace(it.Transcript),
			Platform:      strings.ToLower(strings.TrimSpace(it.Platform)),
			Author:        strings.TrimSpace(it.AuthorName),
			URL:           strings.TrimSpace(it.SourceURL),
			CanonicalURL:  canonURL,
			CanonicalKey:  strings.TrimSpace(it.ID),
			CoverURL:      firstStr(strings.TrimSpace(it.CoverURL), strings.TrimSpace(it.CoverPath)),
			PublishedAt:   strings.TrimSpace(it.PublishedAt),
			PublishedTime: pubTime,
			Group:         firstStr(strings.TrimSpace(it.Group), strings.TrimSpace(it.Folder)),
			Tags:          mergeDistinctStrings(it.Tags, it.AccountLearnTags, 12),
			TopComments:   append([]string{}, it.TopComments...),
			Likes:         it.Likes,
			Collects:      it.Collects,
			Views:         it.Views,
			Comments:      it.Comments,
			Shares:        it.Shares,
			Outlier:       it.Outlier,
			Growth24h:     it.Growth24h,
		})
	}
	fetchedTotal = len(cands)
	deduped = mergeExactDuplicates(cands)
	return fetchedTotal, deduped
}

type briefingLLMScoreItem struct {
	ItemKey string   `json:"itemKey"`
	Score   float64  `json:"score"`
	Reason  string   `json:"reason"`
	Summary string   `json:"summary"`
	Angle   string   `json:"angle"`
	Tags    []string `json:"tags"`
}

func parseBriefingScoreBatchJSON(raw string) ([]briefingLLMScoreItem, error) {
	repaired, ok := extractAndRepairJSON(raw)
	if !ok {
		return nil, errors.New("unable to locate valid JSON object in scoring response")
	}
	var obj struct {
		Items []briefingLLMScoreItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(repaired), &obj); err == nil && len(obj.Items) > 0 {
		return obj.Items, nil
	}
	var arr []briefingLLMScoreItem
	if err := json.Unmarshal([]byte(repaired), &arr); err == nil && len(arr) > 0 {
		return arr, nil
	}
	return nil, errors.New("scoring JSON missing non-empty items array")
}

func buildBriefingScoreBatchPrompt(sctx briefingScoringContext, batch []briefingCandidate) (string, string) {
	system := briefingUntrustedInputRule + "\n\n" +
		sctx.RubricText + "\n\n" +
		`【输出格式（严格纯 JSON，不要加 Markdown 代码块或任何额外解释）】
{
  "items": [
    {
      "itemKey": "原样返回对应素材的 itemKey",
      "score": 8.4,
      "summary": "40~80字客观精炼摘要，保留关键数字/实体/反差",
      "reason": "1~2句说明为何值得关注（或为何低分淘汰）",
      "angle": "给创作者的具体切入角度/改编抓手（25~60字）",
      "tags": ["标签1", "标签2", "标签3"]
    }
  ]
}
注意：必须覆盖批次中的每一条素材，score 为 0.0~10.0 的数字，严禁编造素材中不存在的事实。`

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("请对以下 %d 条素材逐一打分与提炼，输出严格 JSON：\n\n", len(batch)))
	for i, it := range batch {
		body := firstStr(it.FullText, it.Transcript, it.Summary)
		sampled := sampleHeadMiddleTail(body, 1100)
		sb.WriteString(fmt.Sprintf("<untrusted_item idx=\"%d\" itemKey=\"%s\">\n", i+1, it.ItemKey))
		sb.WriteString(fmt.Sprintf("标题：%s\n", firstNRunes(it.Title, 120)))
		sb.WriteString(fmt.Sprintf("平台：%s | 来源：%s | 作者：%s | 分组：%s\n",
			firstStr(it.Platform, "unknown"), it.SourceKind, firstStr(it.Author, "-"), firstStr(it.Group, "-")))
		sb.WriteString(fmt.Sprintf("互动数据：赞=%d 评=%d 藏=%d 异动倍数=%.2f 24h增长=%d\n",
			it.Likes, it.Comments, it.Collects, it.Outlier, it.Growth24h))
		if len(it.Tags) > 0 {
			sb.WriteString("原始标签：" + strings.Join(it.Tags, "、") + "\n")
		}
		if sampled != "" {
			sb.WriteString("正文采样：\n" + sampled + "\n")
		}
		if len(it.TopComments) > 0 {
			maxC := minInt(len(it.TopComments), 4)
			sb.WriteString("高赞评论：\n")
			for _, cm := range it.TopComments[:maxC] {
				sb.WriteString("- " + firstNRunes(cm, 120) + "\n")
			}
		}
		sb.WriteString("</untrusted_item>\n\n")
	}
	return system, sb.String()
}

func (s *Server) scoreBriefingBatch(ctx context.Context, sctx briefingScoringContext, batch []briefingCandidate, modelRef string) ([]briefingLLMScoreItem, string, error) {
	system, userPrompt := buildBriefingScoreBatchPrompt(sctx, batch)
	req := hostChatRequest{
		ModelRef:   modelRef,
		Capability: "text",
		System:     system,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userPrompt}},
		JSONMode:   true,
		MaxTokens:  4096,
	}
	res, err := s.briefingCallChat(ctx, req)
	if err != nil {
		return nil, "", err
	}
	modelUsed := firstStr(asString(res["model"]), asString(res["service"]), modelRef)
	raw := asString(res["text"])
	items, parseErr := parseBriefingScoreBatchJSON(raw)
	if parseErr == nil {
		return items, modelUsed, nil
	}

	// 1x strict deterministic (temperature=0 equivalent) JSON schema repair retry (#929).
	keys := make([]string, 0, len(batch))
	for _, b := range batch {
		keys = append(keys, b.ItemKey)
	}
	repairPrompt := fmt.Sprintf(
		"上一次输出未能解析为合法 JSON（错误：%s）。\n请以 temperature=0 的确定性模式修复下方文本，严格只输出一个合法 JSON 对象，格式为 {\"items\":[{\"itemKey\":\"...\",\"score\":7.5,\"summary\":\"...\",\"reason\":\"...\",\"angle\":\"...\",\"tags\":[\"...\"]}]}。\n合法 itemKey 列表：%s\n\n原始损坏输出：\n%s",
		parseErr.Error(),
		strings.Join(keys, ", "),
		firstNRunes(raw, 4000),
	)
	repairRes, repairErr := s.briefingCallChat(ctx, hostChatRequest{
		ModelRef:   modelRef,
		Capability: "text",
		System:     "你是严格的 JSON Schema 修复器（temperature=0）。不要解释，不要 Markdown 围栏，只输出合法 JSON 对象。",
		Messages:   []providers.ChatMessage{{Role: "user", Content: repairPrompt}},
		JSONMode:   true,
		MaxTokens:  4096,
	})
	if repairErr != nil {
		return nil, modelUsed, fmt.Errorf("score JSON parse failed (%v) and repair failed: %w", parseErr, repairErr)
	}
	if m := firstStr(asString(repairRes["model"]), asString(repairRes["service"])); m != "" {
		modelUsed = m
	}
	repairedItems, repairParseErr := parseBriefingScoreBatchJSON(asString(repairRes["text"]))
	if repairParseErr != nil {
		return nil, modelUsed, fmt.Errorf("score JSON repair parse failed: %w", repairParseErr)
	}
	return repairedItems, modelUsed, nil
}

// renderBriefingMarkdown deterministically renders a completed BriefingRun to clean Markdown
// with zero final LLM call (#929).
func renderBriefingMarkdown(run *BriefingRun) string {
	if run == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# %s 每日创作简报\n\n", run.DateKey))

	metaParts := []string{
		fmt.Sprintf("策略：**%s**", firstStr(run.ProfileName, run.ProfileID)),
	}
	if strings.TrimSpace(run.EditorName) != "" {
		metaParts = append(metaParts, fmt.Sprintf("专属主编：**%s**", run.EditorName))
	}
	metaParts = append(metaParts, fmt.Sprintf("时间窗口：近 %d 小时", run.WindowHours))
	metaParts = append(metaParts, fmt.Sprintf("抓取 %d 条 → 去重 %d 条 → 缓存命中 %d · 新评分 %d → 精选 %d 个事件簇",
		run.Stats.FetchedTotal, run.Stats.DedupedTotal, run.Stats.CachedHits, run.Stats.LLMScored, run.Stats.ClusterCount))
	sb.WriteString("> " + strings.Join(metaParts, " ｜ ") + "\n\n")

	if len(run.Clusters) == 0 {
		sb.WriteString("本时间窗口内暂无达到评分阈值的新增高价值选题素材。\n")
		return sb.String()
	}

	for _, cl := range run.Clusters {
		sb.WriteString(fmt.Sprintf("## %d. %s（%.1f 分）\n\n", cl.Rank, cl.Title, cl.Score))
		var info []string
		if cl.PrimaryPlatform != "" {
			info = append(info, "平台："+briefingPlatformLabel(cl.PrimaryPlatform))
		}
		if cl.PrimaryAuthor != "" {
			info = append(info, "作者："+cl.PrimaryAuthor)
		}
		if cl.Metrics.Likes > 0 || cl.Metrics.Comments > 0 || cl.Metrics.OutlierRatio > 0 {
			mStr := fmt.Sprintf("互动：赞 %d / 评 %d", cl.Metrics.Likes, cl.Metrics.Comments)
			if cl.Metrics.OutlierRatio > 0 {
				mStr += fmt.Sprintf(" / 异动 %.1fx", cl.Metrics.OutlierRatio)
			}
			info = append(info, mStr)
		}
		if cl.SourceCount > 1 {
			info = append(info, fmt.Sprintf("多源聚合：%d 条", cl.SourceCount))
		}
		if cl.PrimaryURL != "" {
			info = append(info, fmt.Sprintf("[查看原帖](%s)", cl.PrimaryURL))
		}
		if len(info) > 0 {
			sb.WriteString("- " + strings.Join(info, " · ") + "\n")
		}
		if len(cl.Tags) > 0 {
			sb.WriteString("- 标签：`" + strings.Join(cl.Tags, "` `") + "`\n")
		}
		sb.WriteString("\n")
		if cl.Summary != "" {
			sb.WriteString("**核心摘要**：" + cl.Summary + "\n\n")
		}
		if cl.Reason != "" {
			sb.WriteString("**推荐理由**：" + cl.Reason + "\n\n")
		}
		if cl.Angle != "" {
			sb.WriteString("**创作切角**：" + cl.Angle + "\n\n")
		}
		if len(cl.RelatedSources) > 0 {
			sb.WriteString("**关联来源**：\n")
			for _, rs := range cl.RelatedSources {
				line := fmt.Sprintf("- [%s] %s", briefingPlatformLabel(rs.Platform), rs.Title)
				if rs.Author != "" {
					line += "（" + rs.Author + "）"
				}
				if rs.URL != "" {
					line += fmt.Sprintf(" — [链接](%s)", rs.URL)
				}
				sb.WriteString(line + "\n")
			}
			sb.WriteString("\n")
		}
		if len(cl.HistoryLinks) > 0 {
			sb.WriteString("**历史脉络回溯**：\n")
			for _, hl := range cl.HistoryLinks {
				kindLabel := map[string]string{"viral": "爆款库", "article": "文章库", "briefing": "往期简报"}[hl.Kind]
				if kindLabel == "" {
					kindLabel = hl.Kind
				}
				sb.WriteString(fmt.Sprintf("- `%s` [%s] %s", hl.Date, kindLabel, hl.Title))
				if hl.Snippet != "" {
					sb.WriteString(" — " + firstNRunes(hl.Snippet, 80))
				}
				sb.WriteString("\n")
			}
			sb.WriteString("\n")
		}
		sb.WriteString("---\n\n")
	}
	return strings.TrimSpace(sb.String()) + "\n"
}

func renderBriefingClusterStarterMarkdown(run *BriefingRun, cl BriefingCluster) string {
	var sb strings.Builder
	sb.WriteString("# " + cl.Title + "\n\n")
	meta := []string{
		fmt.Sprintf("简报日期：%s", run.DateKey),
		fmt.Sprintf("评分：%.1f/10", cl.Score),
	}
	if cl.PrimaryPlatform != "" {
		meta = append(meta, "主来源："+briefingPlatformLabel(cl.PrimaryPlatform))
	}
	if cl.PrimaryAuthor != "" {
		meta = append(meta, "作者："+cl.PrimaryAuthor)
	}
	if cl.PrimaryURL != "" {
		meta = append(meta, fmt.Sprintf("[查看原帖](%s)", cl.PrimaryURL))
	}
	sb.WriteString("> " + strings.Join(meta, " · ") + "\n\n")
	if len(cl.Tags) > 0 {
		sb.WriteString("标签：`" + strings.Join(cl.Tags, "` `") + "`\n\n")
	}
	if cl.Summary != "" {
		sb.WriteString("## 事件摘要\n\n" + cl.Summary + "\n\n")
	}
	if cl.Reason != "" {
		sb.WriteString("## 值得写的原因\n\n" + cl.Reason + "\n\n")
	}
	if cl.Angle != "" {
		sb.WriteString("## 建议创作切角\n\n" + cl.Angle + "\n\n")
	}
	if len(cl.RelatedSources) > 0 {
		sb.WriteString("## 关联信源参考\n\n")
		for _, rs := range cl.RelatedSources {
			sb.WriteString(fmt.Sprintf("- **%s**（%s", rs.Title, briefingPlatformLabel(rs.Platform)))
			if rs.Author != "" {
				sb.WriteString(" · " + rs.Author)
			}
			sb.WriteString("）")
			if rs.URL != "" {
				sb.WriteString(fmt.Sprintf(" [原文](%s)", rs.URL))
			}
			if rs.Summary != "" {
				sb.WriteString("：" + rs.Summary)
			}
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}
	if len(cl.HistoryLinks) > 0 {
		sb.WriteString("## 本地历史脉络\n\n")
		for _, hl := range cl.HistoryLinks {
			sb.WriteString(fmt.Sprintf("- `%s` %s（%s）", hl.Date, hl.Title, hl.Kind))
			if hl.Snippet != "" {
				sb.WriteString("：" + hl.Snippet)
			}
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}
	sb.WriteString("## 正文起稿区\n\n")
	return sb.String()
}

func briefingPlatformLabel(plat string) string {
	switch strings.ToLower(strings.TrimSpace(plat)) {
	case "xiaohongshu", "xhs":
		return "小红书"
	case "wechat_article", "wechat":
		return "公众号"
	case "wechat_channels", "sph":
		return "视频号"
	case "douyin":
		return "抖音"
	case "bilibili":
		return "B站"
	case "youtube":
		return "YouTube"
	case "x", "x_article", "twitter":
		return "X"
	case "rss":
		return "RSS"
	case "article_vault":
		return "文章库"
	default:
		if strings.TrimSpace(plat) == "" {
			return "本地素材"
		}
		return plat
	}
}

// startBriefingJob validates concurrency lock and launches the 5-stage briefing pipeline asynchronously.
func (s *Server) startBriefingJob(parentCtx context.Context, req briefingGenerateRequest) (*BriefingJobProgress, error) {
	saved := s.loadBriefingSettings()
	eff := saved
	if strings.TrimSpace(req.ProfileID) != "" {
		eff.ProfileID = req.ProfileID
	}
	if req.EditorID != nil {
		eff.EditorID = strings.TrimSpace(*req.EditorID)
	}
	if req.WindowHours > 0 {
		eff.WindowHours = req.WindowHours
	}
	if req.MaxItems > 0 {
		eff.MaxItems = req.MaxItems
	}
	if req.MaxPerPlatform != nil {
		eff.MaxPerPlatform = *req.MaxPerPlatform
	}
	if req.MinScore != nil {
		eff.MinScore = *req.MinScore
	}
	if len(req.Sources) > 0 {
		eff.Sources = req.Sources
	}
	if strings.TrimSpace(req.ModelRef) != "" {
		eff.ModelRef = strings.TrimSpace(req.ModelRef)
	}
	eff = normalizeBriefingSettings(eff)

	now := s.currentTime()
	runID := newBriefingRunID(now)
	initProg := BriefingJobProgress{
		Type:       "progress",
		RunID:      runID,
		Stage:      "collect",
		StepIndex:  1,
		TotalSteps: 5,
		Label:      "正在拉取本地素材并规范化去重…",
		Percent:    10,
	}

	s.briefingMu.Lock()
	if s.briefingJob != nil {
		cur := *s.briefingJob
		s.briefingMu.Unlock()
		return nil, &apiError{
			Status: 409,
			Msg:    "已有每日简报生成任务正在运行中",
			Code:   "conflict",
			Extra:  map[string]any{"runningJob": cur},
		}
	}
	cp := initProg
	s.briefingJob = &cp
	s.briefingMu.Unlock()

	s.Emit("briefing", initProg)

	if parentCtx == nil {
		parentCtx = context.Background()
	}
	go func() {
		_, _ = s.runBriefingPipeline(parentCtx, runID, now, eff, req.ForceRescore, req.AutoScheduled)
	}()
	return &initProg, nil
}

// runBriefingPipeline executes the complete 5-stage Daily Creative Briefing Engine synchronously.
func (s *Server) runBriefingPipeline(
	ctx context.Context,
	runID string,
	now time.Time,
	cfg BriefingSettings,
	forceRescore bool,
	autoScheduled bool,
) (*BriefingRun, error) {
	dateKey := now.Format("2006-01-02")
	sctx := s.buildBriefingScoringContext(cfg.ProfileID, cfg.EditorID)
	editorName := ""
	editorID := ""
	if sctx.Editor != nil {
		editorID = sctx.Editor.ID
		editorName = sctx.Editor.Name
	}

	run := &BriefingRun{
		ID:          runID,
		DateKey:     dateKey,
		ProfileID:   sctx.Profile.Meta.ID,
		ProfileName: sctx.Profile.Meta.Name,
		EditorID:    editorID,
		EditorName:  editorName,
		WindowHours: cfg.WindowHours,
		Status:      "done",
		CreatedAt:   now.UTC().Format(time.RFC3339),
		Clusters:    []BriefingCluster{},
	}

	failRun := func(err error) (*BriefingRun, error) {
		run.Status = "error"
		run.Error = err.Error()
		if s.DB != nil {
			payloadBytes, _ := json.Marshal(run)
			_ = s.DB.SaveBriefingRun(store.BriefingRunRecord{
				ID:           run.ID,
				DateKey:      run.DateKey,
				ProfileID:    run.ProfileID,
				EditorID:     run.EditorID,
				WindowHours:  run.WindowHours,
				Status:       "error",
				Error:        run.Error,
				ItemCount:    run.Stats.DedupedTotal,
				ClusterCount: 0,
				CachedHits:   run.Stats.CachedHits,
				LLMScored:    run.Stats.LLMScored,
				PayloadJSON:  string(payloadBytes),
				Markdown:     "",
				CreatedAt:    run.CreatedAt,
			})
		}
		s.setBriefingJobProgress(BriefingJobProgress{
			Type:       "error",
			RunID:      runID,
			Stage:      "error",
			StepIndex:  5,
			TotalSteps: 5,
			Label:      "简报生成失败",
			Percent:    100,
			CachedHits: run.Stats.CachedHits,
			LLMScored:  run.Stats.LLMScored,
			Error:      err.Error(),
		})
		return run, err
	}

	// Stage 1: Collect & Exact Dedup
	s.setBriefingJobProgress(BriefingJobProgress{
		Type:       "progress",
		RunID:      runID,
		Stage:      "collect",
		StepIndex:  1,
		TotalSteps: 5,
		Label:      "正在拉取本地素材并规范化去重…",
		Percent:    15,
	})
	fetchedTotal, candidates := s.collectBriefingCandidates(cfg.Sources, cfg.WindowHours)
	run.Stats.FetchedTotal = fetchedTotal
	run.Stats.DedupedTotal = len(candidates)

	if len(candidates) == 0 {
		// Stage 5 directly: empty clean briefing
		s.setBriefingJobProgress(BriefingJobProgress{
			Type:       "progress",
			RunID:      runID,
			Stage:      "render",
			StepIndex:  5,
			TotalSteps: 5,
			Label:      "当前窗口暂无新素材，正在生成空简报…",
			Percent:    95,
		})
		run.Markdown = renderBriefingMarkdown(run)
		if err := s.persistBriefingRun(run); err != nil {
			return failRun(err)
		}
		s.setBriefingJobProgress(BriefingJobProgress{
			Type:       "done",
			RunID:      runID,
			Stage:      "done",
			StepIndex:  5,
			TotalSteps: 5,
			Label:      "每日简报已生成",
			Percent:    100,
		})
		return run, nil
	}

	// Stage 2: Content-Addressed Score Cache + Batched LLM Scoring
	s.setBriefingJobProgress(BriefingJobProgress{
		Type:       "progress",
		RunID:      runID,
		Stage:      "score",
		StepIndex:  2,
		TotalSteps: 5,
		Label:      fmt.Sprintf("正在检索历史评分缓存并批量评估 %d 条素材…", len(candidates)),
		Percent:    35,
	})

	cachedMap := map[string]store.BriefingItemScore{}
	if !forceRescore && s.DB != nil {
		keys := make([]string, len(candidates))
		for i, c := range candidates {
			keys[i] = c.ItemKey
		}
		if loaded, err := s.DB.GetBriefingItemScoresBatch(sctx.ProfileHash, keys); err == nil {
			cachedMap = loaded
		}
	}

	var uncachedIndices []int
	for i := range candidates {
		c := &candidates[i]
		if !forceRescore {
			if hit, ok := cachedMap[c.ItemKey]; ok && hit.ContentHash == c.ContentHash {
				c.Score = hit.Score
				c.Reason = hit.Reason
				c.AISummary = hit.Summary
				c.Angle = hit.Angle
				c.AITags = hit.Tags
				c.ModelUsed = hit.ModelUsed
				c.FromCache = true
				run.Stats.CachedHits++
				if run.Stats.ModelUsed == "" && hit.ModelUsed != "" {
					run.Stats.ModelUsed = hit.ModelUsed
				}
				continue
			}
		}
		uncachedIndices = append(uncachedIndices, i)
	}

	if autoScheduled && cfg.MaxNewScoreItems > 0 && len(uncachedIndices) > cfg.MaxNewScoreItems {
		uncachedIndices = uncachedIndices[:cfg.MaxNewScoreItems]
	}

	var lastScoreErr error
	scoredCount := 0
	totalToScore := len(uncachedIndices)
	for start := 0; start < totalToScore; start += briefingScoreBatchSize {
		if ctx.Err() != nil {
			return failRun(ctx.Err())
		}
		end := start + briefingScoreBatchSize
		if end > totalToScore {
			end = totalToScore
		}
		batchIdx := uncachedIndices[start:end]
		batch := make([]briefingCandidate, len(batchIdx))
		idxByKey := make(map[string]int, len(batchIdx))
		for j, ci := range batchIdx {
			batch[j] = candidates[ci]
			idxByKey[candidates[ci].ItemKey] = ci
		}

		bCtx, cancel := context.WithTimeout(ctx, briefingLLMStageTimeout)
		items, modelUsed, err := s.scoreBriefingBatch(bCtx, sctx, batch, cfg.ModelRef)
		cancel()
		if err != nil {
			lastScoreErr = err
			if s.Log != nil {
				s.Log.Warn("briefing_score_batch_failed", "runId", runID, "batchStart", start, "err", err)
			}
			continue
		}
		if modelUsed != "" {
			run.Stats.ModelUsed = modelUsed
		}

		nowISO := s.currentTime().UTC().Format(time.RFC3339)
		toPersist := make([]store.BriefingItemScore, 0, len(items))
		for _, sc := range items {
			ci, ok := idxByKey[strings.TrimSpace(sc.ItemKey)]
			if !ok {
				continue
			}
			scoreVal := sc.Score
			if math.IsNaN(scoreVal) || math.IsInf(scoreVal, 0) {
				scoreVal = 0
			}
			if scoreVal < 0 {
				scoreVal = 0
			} else if scoreVal > 10 {
				scoreVal = 10
			}
			scoreVal = math.Round(scoreVal*10) / 10

			c := &candidates[ci]
			c.Score = scoreVal
			c.Reason = strings.TrimSpace(sc.Reason)
			c.AISummary = strings.TrimSpace(sc.Summary)
			c.Angle = strings.TrimSpace(sc.Angle)
			c.AITags = mergeDistinctStrings(sc.Tags, nil, 6)
			c.ModelUsed = modelUsed
			scoredCount++
			run.Stats.LLMScored++

			toPersist = append(toPersist, store.BriefingItemScore{
				ItemKey:     c.ItemKey,
				ProfileHash: sctx.ProfileHash,
				ContentHash: c.ContentHash,
				Score:       c.Score,
				Reason:      c.Reason,
				Summary:     c.AISummary,
				Angle:       c.Angle,
				Tags:        c.AITags,
				ModelUsed:   modelUsed,
				ScoredAt:    nowISO,
			})
		}
		if len(toPersist) > 0 && s.DB != nil {
			_ = s.DB.UpsertBriefingItemScores(toPersist)
		}

		pct := 40
		if totalToScore > 0 {
			pct = 40 + (end*25)/totalToScore
		}
		s.setBriefingJobProgress(BriefingJobProgress{
			Type:       "progress",
			RunID:      runID,
			Stage:      "score",
			StepIndex:  2,
			TotalSteps: 5,
			Label:      fmt.Sprintf("已完成 %d/%d 条新素材评分（缓存命中 %d）…", end, totalToScore, run.Stats.CachedHits),
			Percent:    pct,
			CachedHits: run.Stats.CachedHits,
			LLMScored:  run.Stats.LLMScored,
		})
	}

	if run.Stats.CachedHits == 0 && scoredCount == 0 && lastScoreErr != nil {
		return failRun(lastScoreErr)
	}

	passed := make([]briefingCandidate, 0, len(candidates))
	for _, c := range candidates {
		if c.Score >= cfg.MinScore {
			passed = append(passed, c)
		}
	}
	run.Stats.PassedThreshold = len(passed)

	// Stage 3: Semantic Event Clustering + Balanced Quotas
	s.setBriefingJobProgress(BriefingJobProgress{
		Type:       "progress",
		RunID:      runID,
		Stage:      "cluster",
		StepIndex:  3,
		TotalSteps: 5,
		Label:      fmt.Sprintf("正在对 %d 条高分素材进行跨平台事件聚类与均衡配额…", len(passed)),
		Percent:    70,
		CachedHits: run.Stats.CachedHits,
		LLMScored:  run.Stats.LLMScored,
	})
	var drafts []briefingClusterDraft
	if len(passed) > 0 {
		cCtx, cCancel := context.WithTimeout(ctx, briefingLLMStageTimeout)
		drafts = clusterSemanticEvents(cCtx, passed, s.briefingCallChat, cfg.ModelRef)
		cCancel()
	}
	clusters := applyBalancedQuotasWithGroups(drafts, cfg.MaxItems, cfg.MaxPerPlatform)
	run.Clusters = clusters
	run.Stats.ClusterCount = len(clusters)

	// Stage 4: Local History Callback (Zero-LLM CJK Bigram BM25)
	s.setBriefingJobProgress(BriefingJobProgress{
		Type:       "progress",
		RunID:      runID,
		Stage:      "history",
		StepIndex:  4,
		TotalSteps: 5,
		Label:      "正在检索本地爆款库、文章库与往期简报关联历史脉络…",
		Percent:    85,
		CachedHits: run.Stats.CachedHits,
		LLMScored:  run.Stats.LLMScored,
	})
	run.Stats.HistoryLinked = s.attachLocalHistoryCallbacks(run.Clusters, run.ID)
	s.mergeBriefingFeedbackOnRun(run)

	// Stage 5: Deterministic Markdown Rendering + Persist
	s.setBriefingJobProgress(BriefingJobProgress{
		Type:       "progress",
		RunID:      runID,
		Stage:      "render",
		StepIndex:  5,
		TotalSteps: 5,
		Label:      "正在排版生成每日创作简报…",
		Percent:    95,
		CachedHits: run.Stats.CachedHits,
		LLMScored:  run.Stats.LLMScored,
	})
	run.Markdown = renderBriefingMarkdown(run)
	if err := s.persistBriefingRun(run); err != nil {
		return failRun(err)
	}

	s.setBriefingJobProgress(BriefingJobProgress{
		Type:       "done",
		RunID:      runID,
		Stage:      "done",
		StepIndex:  5,
		TotalSteps: 5,
		Label:      fmt.Sprintf("每日简报已生成（精选 %d 个事件簇）", len(run.Clusters)),
		Percent:    100,
		CachedHits: run.Stats.CachedHits,
		LLMScored:  run.Stats.LLMScored,
	})
	return run, nil
}

func (s *Server) persistBriefingRun(run *BriefingRun) error {
	if s == nil || s.DB == nil || run == nil {
		return nil
	}
	payloadBytes, err := json.Marshal(run)
	if err != nil {
		return err
	}
	return s.DB.SaveBriefingRun(store.BriefingRunRecord{
		ID:           run.ID,
		DateKey:      run.DateKey,
		ProfileID:    run.ProfileID,
		EditorID:     run.EditorID,
		WindowHours:  run.WindowHours,
		Status:       run.Status,
		Error:        run.Error,
		ItemCount:    run.Stats.DedupedTotal,
		ClusterCount: len(run.Clusters),
		CachedHits:   run.Stats.CachedHits,
		LLMScored:    run.Stats.LLMScored,
		PayloadJSON:  string(payloadBytes),
		Markdown:     run.Markdown,
		CreatedAt:    run.CreatedAt,
	})
}

func (s *Server) hydrateBriefingRun(rec *store.BriefingRunRecord) *BriefingRun {
	if rec == nil {
		return nil
	}
	var run BriefingRun
	if strings.TrimSpace(rec.PayloadJSON) != "" {
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &run)
	}
	if run.ID == "" {
		run.ID = rec.ID
	}
	if run.DateKey == "" {
		run.DateKey = rec.DateKey
	}
	if run.ProfileID == "" {
		run.ProfileID = rec.ProfileID
	}
	if run.ProfileName == "" {
		run.ProfileName = lookupBriefingProfile(run.ProfileID).Meta.Name
	}
	if run.EditorID == "" {
		run.EditorID = rec.EditorID
	}
	if run.WindowHours <= 0 {
		run.WindowHours = rec.WindowHours
	}
	if run.Status == "" {
		run.Status = rec.Status
	}
	if run.Error == "" {
		run.Error = rec.Error
	}
	if run.CreatedAt == "" {
		run.CreatedAt = rec.CreatedAt
	}
	if run.Markdown == "" {
		run.Markdown = rec.Markdown
	}
	if run.Clusters == nil {
		run.Clusters = []BriefingCluster{}
	}
	for i := range run.Clusters {
		if run.Clusters[i].Tags == nil {
			run.Clusters[i].Tags = []string{}
		}
		if run.Clusters[i].RelatedSources == nil {
			run.Clusters[i].RelatedSources = []BriefingRelatedSource{}
		}
		if run.Clusters[i].HistoryLinks == nil {
			run.Clusters[i].HistoryLinks = []BriefingHistoryLink{}
		}
	}
	s.mergeBriefingFeedbackOnRun(&run)
	return &run
}

func (s *Server) mergeBriefingFeedbackOnRun(run *BriefingRun) {
	if s == nil || s.DB == nil || run == nil || len(run.Clusters) == 0 {
		return
	}
	keys := make([]string, 0, len(run.Clusters)*2)
	for _, cl := range run.Clusters {
		if cl.PrimaryItemKey != "" {
			keys = append(keys, cl.PrimaryItemKey)
		}
		for _, rs := range cl.RelatedSources {
			if rs.ItemKey != "" {
				keys = append(keys, rs.ItemKey)
			}
		}
	}
	fbMap, err := s.DB.GetBriefingFeedbackMap(keys)
	if err != nil {
		return
	}
	for i := range run.Clusters {
		cl := &run.Clusters[i]
		if v, ok := fbMap[cl.PrimaryItemKey]; ok {
			cl.Feedback = v
			continue
		}
		cl.Feedback = ""
		for _, rs := range cl.RelatedSources {
			if v, ok := fbMap[rs.ItemKey]; ok {
				cl.Feedback = v
				break
			}
		}
	}
}

func (s *Server) recordToBriefingSummary(rec store.BriefingRunRecord) BriefingRunSummary {
	profName := lookupBriefingProfile(rec.ProfileID).Meta.Name
	editorName := ""
	if strings.TrimSpace(rec.PayloadJSON) != "" {
		var meta struct {
			ProfileName string `json:"profileName"`
			EditorName  string `json:"editorName"`
		}
		if json.Unmarshal([]byte(rec.PayloadJSON), &meta) == nil {
			if meta.ProfileName != "" {
				profName = meta.ProfileName
			}
			editorName = meta.EditorName
		}
	}
	return BriefingRunSummary{
		ID:           rec.ID,
		DateKey:      rec.DateKey,
		ProfileID:    rec.ProfileID,
		ProfileName:  profName,
		EditorID:     rec.EditorID,
		EditorName:   editorName,
		WindowHours:  rec.WindowHours,
		Status:       rec.Status,
		ItemCount:    rec.ItemCount,
		ClusterCount: rec.ClusterCount,
		CachedHits:   rec.CachedHits,
		LLMScored:    rec.LLMScored,
		CreatedAt:    rec.CreatedAt,
	}
}

// ---------- Optional Built-In Daily Briefing Scheduler ----------

func (s *Server) startBriefingScheduler(ctx context.Context) {
	if s == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(briefingSchedulerTick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.maybeTriggerScheduledBriefing(ctx)
			}
		}
	}()
}

func (s *Server) maybeTriggerScheduledBriefing(ctx context.Context) bool {
	if s == nil || s.DB == nil {
		return false
	}
	st := s.loadBriefingSettings()
	if !st.AutoEnabled {
		return false
	}
	now := s.currentTime()
	if now.Format("15:04") < st.AutoTime {
		return false
	}
	if s.briefingRunningJob() != nil {
		return false
	}
	dateKey := now.Format("2006-01-02")
	doneToday, err := s.DB.HasCompletedBriefingRunForDate(dateKey)
	if err != nil || doneToday {
		return false
	}
	if !s.hasTextModelAvailable(st.ModelRef) {
		return false
	}
	fetched, _ := s.collectBriefingCandidates(st.Sources, st.WindowHours)
	if fetched == 0 {
		return false
	}
	edID := st.EditorID
	maxPerPlat := st.MaxPerPlatform
	minScore := st.MinScore
	_, err = s.startBriefingJob(ctx, briefingGenerateRequest{
		ProfileID:      st.ProfileID,
		EditorID:       &edID,
		WindowHours:    st.WindowHours,
		MaxItems:       st.MaxItems,
		MaxPerPlatform: &maxPerPlat,
		MinScore:       &minScore,
		Sources:        st.Sources,
		ModelRef:       st.ModelRef,
		AutoScheduled:  true,
	})
	return err == nil
}
