package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
)

func TestBriefingURLCanonicalizationAndExactDedup(t *testing.T) {
	u1 := canonicalizeBriefingURL("HTTPS://Example.COM:443/post/123/?utm_source=x&fbclid=abc&keep=2&spm=1&xsec_token=tok&vd_source=v&ref_src=tw&a=1#section")
	u2 := canonicalizeBriefingURL("https://example.com/post/123?a=1&keep=2&gclid=99&from=groupmessage&isappinstalled=0&share_token=st&ref=hn")
	if u1 != u2 {
		t.Fatalf("expected identical canonical URLs:\n  u1=%s\n  u2=%s", u1, u2)
	}
	if u1 != "https://example.com/post/123?a=1&keep=2" {
		t.Fatalf("unexpected canonical URL: %s", u1)
	}
	uHTTP := canonicalizeBriefingURL("http://blog.test:80/a/b/")
	if uHTTP != "http://blog.test/a/b" {
		t.Fatalf("expected default :80 stripped, got %s", uHTTP)
	}

	// mergeExactDuplicates keeps longest-content primary and merges relatedSources, comments, tags, and peak metrics
	merged := mergeExactDuplicates([]briefingCandidate{
		{
			ItemKey:      "k_short",
			Title:        "短版本笔记",
			Summary:      "简短摘要",
			FullText:     "短正文",
			Platform:     "rss",
			Author:       "转载号",
			URL:          "https://example.com/post/123?utm_medium=social",
			CanonicalURL: u1,
			Likes:        120,
			Tags:         []string{"AI", "转载"},
			TopComments:  []string{"评论A", "评论B"},
		},
		{
			ItemKey:      "k_long",
			Title:        "完整深度拆解版",
			Summary:      "详细摘要内容",
			FullText:     strings.Repeat("这是一段非常详尽的一手深度实测正文内容，包含步骤和成本数据。", 5),
			Platform:     "xiaohongshu",
			Author:       "原作者",
			URL:          "https://example.com/post/123?xsec_token=xyz",
			CanonicalURL: u2,
			Likes:        80,
			Comments:     45,
			Tags:         []string{"AI", "实测"},
			TopComments:  []string{"评论B", "评论C"},
		},
		{
			ItemKey:      "k_other",
			Title:        "独立不重复事件",
			FullText:     "另一件事",
			Platform:     "douyin",
			URL:          "https://other.example/999",
			CanonicalURL: "https://other.example/999",
		},
	})
	if len(merged) != 2 {
		t.Fatalf("expected 2 merged groups, got %d", len(merged))
	}
	if merged[0].ItemKey != "k_long" {
		t.Fatalf("expected longest-content item k_long as primary, got %s", merged[0].ItemKey)
	}
	if merged[0].Likes != 120 || merged[0].Comments != 45 {
		t.Fatalf("expected merged peak metrics likes=120 comments=45, got likes=%d comments=%d", merged[0].Likes, merged[0].Comments)
	}
	if len(merged[0].TopComments) != 3 {
		t.Fatalf("expected 3 deduplicated comments, got %v", merged[0].TopComments)
	}
	if len(merged[0].Tags) != 3 {
		t.Fatalf("expected 3 deduplicated tags, got %v", merged[0].Tags)
	}
	if len(merged[0].RelatedSources) != 1 || merged[0].RelatedSources[0].ItemKey != "k_short" {
		t.Fatalf("expected 1 relatedSource k_short, got %+v", merged[0].RelatedSources)
	}
}

func TestBriefingSampleHeadMiddleTailAndProfileRubric(t *testing.T) {
	short := "短文本不截断"
	if got := sampleHeadMiddleTail(short, 100); got != short {
		t.Fatalf("short text altered: %q", got)
	}

	headMarker := "HEAD_START_MARKER_" + strings.Repeat("甲", 180)
	midMarker := strings.Repeat("乙", 160) + "MIDDLE_ANCHOR_TAG" + strings.Repeat("丙", 160)
	tailMarker := strings.Repeat("丁", 180) + "_TAIL_END_MARKER"
	full := headMarker + midMarker + tailMarker
	sampled := sampleHeadMiddleTail(full, 200)
	if len([]rune(sampled)) > 200 {
		t.Fatalf("expected sampled rune len <= 200, got %d", len([]rune(sampled)))
	}
	if !strings.Contains(sampled, "HEAD_START_MARKER") {
		t.Fatalf("head missing from sample: %s", sampled)
	}
	if !strings.Contains(sampled, "MIDDLE_ANCHOR_TAG") {
		t.Fatalf("middle missing from sample: %s", sampled)
	}
	if !strings.Contains(sampled, "TAIL_END_MARKER") {
		t.Fatalf("tail missing from sample: %s", sampled)
	}

	// Profile rubric + TopicEditor injection + feedback anchor hashing
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	baseCtx := srv.buildBriefingScoringContext("ai_tech_radar", "")
	if baseCtx.Profile.Meta.ID != "ai_tech_radar" || baseCtx.ProfileHash == "" {
		t.Fatalf("unexpected base context: %+v", baseCtx)
	}

	ed := &TopicEditorDoc{
		ID:           "te_brief_test",
		Name:         "毒舌AI主编",
		Platform:     "xiaohongshu",
		Niche:        "AI效率工具",
		Version:      2,
		TasteProfile: "只看可复现工程工作流",
		AntiPatterns: []string{"纯吹牛营销通稿"},
		CompiledMD:   "# 毒舌AI主编规则\n必须包含真实命令行与成本数字。",
	}
	if err := srv.saveTopicEditor(ed); err != nil {
		t.Fatal(err)
	}

	edCtx := srv.buildBriefingScoringContext("ai_tech_radar", ed.ID)
	if edCtx.Editor == nil || !strings.Contains(edCtx.RubricText, "必须包含真实命令行与成本数字") {
		t.Fatalf("expected editor CompiledMD injected into rubric: %s", edCtx.RubricText)
	}
	if edCtx.ProfileHash == baseCtx.ProfileHash {
		t.Fatalf("expected different ProfileHash when editor is bound")
	}

	// Adding feedback changes ProfileHash and injects anchor text
	if err := srv.DB.SaveBriefingFeedback(store.BriefingFeedbackRecord{
		ItemKey:  "item_liked",
		Title:    "手绘工作流实测",
		Platform: "xiaohongshu",
		Verdict:  "up",
		Reason:   "细节极好",
	}); err != nil {
		t.Fatal(err)
	}
	fbCtx := srv.buildBriefingScoringContext("ai_tech_radar", ed.ID)
	if fbCtx.ProfileHash == edCtx.ProfileHash {
		t.Fatalf("expected ProfileHash to change when feedback changes")
	}
	if !strings.Contains(fbCtx.RubricText, "手绘工作流实测") || !strings.Contains(fbCtx.RubricText, "偏好点赞(+)") {
		t.Fatalf("expected feedback anchor in rubric: %s", fbCtx.RubricText)
	}
}

func TestBriefingUnionFindClusteringAndFailOpen(t *testing.T) {
	items := []briefingCandidate{
		{ItemKey: "k0", Title: "A公司发布新模型", Platform: "x", Score: 8.2, URL: "https://x.com/1"},
		{ItemKey: "k1", Title: "实测A公司新模型价格砍半", Platform: "xiaohongshu", Score: 9.1, URL: "https://xhs.com/2"},
		{ItemKey: "k2", Title: "深度拆解A公司新模型架构", Platform: "wechat_article", Score: 8.5, URL: "https://mp.qq.com/3"},
		{ItemKey: "k3", Title: "完全无关的咖啡店探店指南", Platform: "douyin", Score: 7.4, URL: "https://dy.com/4"},
	}

	// Transitive closure: [0,1] + [1,2] => {0,1,2} merged under highest-scored primary k1 (9.1)
	drafts := clusterSemanticEvents(context.Background(), items, func(ctx context.Context, req hostChatRequest) (map[string]any, error) {
		return map[string]any{
			"text": `{"groups": [[0, 1], [1, 2]]}`,
		}, nil
	}, "")
	if len(drafts) != 2 {
		t.Fatalf("expected 2 clusters after transitive union-find, got %d", len(drafts))
	}
	if drafts[0].Cluster.PrimaryItemKey != "k1" || drafts[0].Cluster.SourceCount != 3 || len(drafts[0].Cluster.RelatedSources) != 2 {
		t.Fatalf("expected k1 as primary with 3 sources, got %+v", drafts[0].Cluster)
	}
	if drafts[1].Cluster.PrimaryItemKey != "k3" || drafts[1].Cluster.SourceCount != 1 {
		t.Fatalf("expected k3 singleton, got %+v", drafts[1].Cluster)
	}

	// Fail-open on LLM error
	errDrafts := clusterSemanticEvents(context.Background(), items, func(ctx context.Context, req hostChatRequest) (map[string]any, error) {
		return nil, errors.New("upstream 503")
	}, "")
	if len(errDrafts) != 4 {
		t.Fatalf("expected fail-open 4 singleton clusters on error, got %d", len(errDrafts))
	}

	// Fail-open on malformed JSON
	badDrafts := clusterSemanticEvents(context.Background(), items, func(ctx context.Context, req hostChatRequest) (map[string]any, error) {
		return map[string]any{"text": "not json at all {{{"}, nil
	}, "")
	if len(badDrafts) != 4 {
		t.Fatalf("expected fail-open 4 singleton clusters on malformed JSON, got %d", len(badDrafts))
	}
}

func TestBriefingBalancedQuotas(t *testing.T) {
	var drafts []briefingClusterDraft
	// 6 xiaohongshu items in group A, 4 douyin items in group B, 2 wechat items in group C
	for i := 0; i < 6; i++ {
		drafts = append(drafts, briefingClusterDraft{
			Cluster: BriefingCluster{
				Title:           fmt.Sprintf("XHS-%d", i),
				Score:           9.5 - float64(i)*0.1,
				PrimaryPlatform: "xiaohongshu",
				PrimaryItemKey:  fmt.Sprintf("xhs_%d", i),
			},
			Group: "ai",
		})
	}
	for i := 0; i < 4; i++ {
		drafts = append(drafts, briefingClusterDraft{
			Cluster: BriefingCluster{
				Title:           fmt.Sprintf("DY-%d", i),
				Score:           8.5 - float64(i)*0.1,
				PrimaryPlatform: "douyin",
				PrimaryItemKey:  fmt.Sprintf("dy_%d", i),
			},
			Group: "design",
		})
	}
	for i := 0; i < 2; i++ {
		drafts = append(drafts, briefingClusterDraft{
			Cluster: BriefingCluster{
				Title:           fmt.Sprintf("WX-%d", i),
				Score:           7.8 - float64(i)*0.1,
				PrimaryPlatform: "wechat_article",
				PrimaryItemKey:  fmt.Sprintf("wx_%d", i),
			},
			Group: "biz",
		})
	}

	res := applyBalancedQuotasWithGroups(drafts, 6, 3)
	if len(res) != 6 {
		t.Fatalf("expected 6 items, got %d", len(res))
	}
	platCounts := map[string]int{}
	for i, c := range res {
		if c.Rank != i+1 || c.ID != fmt.Sprintf("cls_%d", i+1) {
			t.Fatalf("bad rank/id at %d: %+v", i, c)
		}
		platCounts[c.PrimaryPlatform]++
	}
	if platCounts["xiaohongshu"] > 3 || platCounts["douyin"] > 3 {
		t.Fatalf("maxPerPlatform=3 violated: %+v", platCounts)
	}

	// maxPerPlatform == 0 means unlimited ("不限制"): all 6 top-scoring xiaohongshu items can pass
	unlimited := applyBalancedQuotasWithGroups(drafts[:6], 6, 0)
	if len(unlimited) != 6 {
		t.Fatalf("expected 6 items with maxPerPlatform=0 (unlimited), got %d", len(unlimited))
	}
	for _, c := range unlimited {
		if c.PrimaryPlatform != "xiaohongshu" {
			t.Fatalf("unexpected platform in unlimited slice: %+v", c)
		}
	}
}

func TestBriefingLocalHistoryRecallBM25(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	vaultDir := filepath.Join(t.TempDir(), "articles")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		st.ArticleVaultDirs = []string{vaultDir}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Seed older Viral Vault item (should match) + same-date item (excluded) + same-URL item (excluded)
	seedViral := func(it viral.Item) {
		raw, _ := json.Marshal(it)
		_ = srv.DB.PutDoc(&store.Doc{
			Kind:      "viral",
			ID:        it.ID,
			Name:      it.Title,
			Data:      raw,
			CreatedAt: it.CapturedAt,
			UpdatedAt: it.UpdatedAt,
		})
	}
	seedViral(viral.Item{
		ID:          "v_old_match",
		Title:       "手绘信息图工作流与矢量风格对比评测",
		Summary:     "详解信息图配色、版式网格和手绘线条一致性。",
		Platform:    "xiaohongshu",
		SourceURL:   "https://xhs.com/old-match",
		Tags:        []string{"信息图", "手绘工作流"},
		PublishedAt: "2026-12-18T10:00:00Z",
		CapturedAt:  "2026-12-18T10:00:00Z",
		UpdatedAt:   "2026-12-18T10:00:00Z",
	})
	seedViral(viral.Item{
		ID:          "v_same_day",
		Title:       "手绘信息图工作流与矢量风格同日重复",
		Summary:     "同一天的文章不应出现在历史回溯里。",
		Platform:    "xiaohongshu",
		SourceURL:   "https://xhs.com/same-day",
		PublishedAt: "2026-12-26T02:00:00Z",
		CapturedAt:  "2026-12-26T02:00:00Z",
		UpdatedAt:   "2026-12-26T02:00:00Z",
	})
	seedViral(viral.Item{
		ID:          "v_same_url",
		Title:       "旧日期但同链接自引用",
		Summary:     "手绘信息图工作流与矢量风格",
		Platform:    "xiaohongshu",
		SourceURL:   "https://xhs.com/current-post?utm_source=copy",
		PublishedAt: "2026-12-10T10:00:00Z",
		CapturedAt:  "2026-12-10T10:00:00Z",
		UpdatedAt:   "2026-12-10T10:00:00Z",
	})
	srv.invalidateViralCache()

	// 2. Seed older Article Vault markdown note with YAML frontmatter + heading
	oldArtPath := filepath.Join(vaultDir, "2026-12-15-手绘信息图实战复盘.md")
	oldArtContent := "---\ncategory: 好用的工具\ndate: 2026-12-15\ntags:\n  - 信息图\n---\n\n# 手绘信息图实战复盘\n\n如何把复杂技术概念转成高收藏手绘信息图工作流与矢量风格。\n"
	if err := os.WriteFile(oldArtPath, []byte(oldArtContent), 0o644); err != nil {
		t.Fatal(err)
	}
	oldMod := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	_ = os.Chtimes(oldArtPath, oldMod, oldMod)

	// 3. Seed prior briefing run
	priorRun := BriefingRun{
		ID:      "brf_20261212_old1",
		DateKey: "2026-12-12",
		Status:  "done",
		Clusters: []BriefingCluster{
			{
				ID:              "cls_1",
				Title:           "开源 Agent 框架评测与成本基准",
				Summary:         "对比 Claude Code 与 Codex CLI 在本地仓库重构中的延迟和 token 成本。",
				PrimaryPlatform: "x",
				PrimaryURL:      "https://x.com/agent-bench",
				Tags:            []string{"Agent", "Codex"},
			},
		},
	}
	pBytes, _ := json.Marshal(priorRun)
	_ = srv.DB.SaveBriefingRun(store.BriefingRunRecord{
		ID:          priorRun.ID,
		DateKey:     priorRun.DateKey,
		Status:      "done",
		PayloadJSON: string(pBytes),
		CreatedAt:   "2026-12-12T08:00:00Z",
	})

	clusters := []BriefingCluster{
		{
			ID:              "cls_1",
			Title:           "手绘信息图工作流2.0升级：矢量风格与版式网格实战",
			Summary:         "结合信息图配色和手绘工作流提升小红书收藏率。",
			Tags:            []string{"信息图", "手绘工作流"},
			PrimaryItemKey:  "u_cur_1",
			PrimarySourceID: "cur_src_1",
			PrimaryURL:      "https://xhs.com/current-post",
			PublishedAt:     "2026-12-26T08:00:00Z",
		},
		{
			ID:              "cls_2",
			Title:           "Codex CLI 与 Claude Code 本地重构成本评测更新",
			Summary:         "最新 Agent 框架基准测试与 token 成本拆解。",
			Tags:            []string{"Agent", "Codex"},
			PrimaryItemKey:  "u_cur_2",
			PrimarySourceID: "cur_src_2",
			PrimaryURL:      "https://x.com/new-agent-bench",
			PublishedAt:     "2026-12-26T08:00:00Z",
		},
	}

	linked := srv.attachLocalHistoryCallbacks(clusters, "brf_current_run")
	if linked != 2 {
		t.Fatalf("expected 2 linked clusters, got %d (c0=%+v, c1=%+v)", linked, clusters[0].HistoryLinks, clusters[1].HistoryLinks)
	}
	if len(clusters[0].HistoryLinks) != 2 {
		t.Fatalf("expected max 2 history links on cluster 0, got %+v", clusters[0].HistoryLinks)
	}
	for _, hl := range clusters[0].HistoryLinks {
		if hl.ID == "v_same_day" || hl.ID == "v_same_url" {
			t.Fatalf("strict exclusion violated, leaked %+v", hl)
		}
		if hl.Date >= "2026-12-26" {
			t.Fatalf("expected strictly older date, got %+v", hl)
		}
		if hl.Kind == "article" {
			if strings.Contains(hl.Snippet, "---") || strings.Contains(hl.Snippet, "category:") || strings.HasPrefix(hl.Snippet, "#") {
				t.Fatalf("expected YAML frontmatter and heading markers stripped from article snippet, got %q", hl.Snippet)
			}
			if !strings.Contains(hl.Snippet, "高收藏手绘信息图工作流与矢量风格") {
				t.Fatalf("expected clean prose in article snippet, got %q", hl.Snippet)
			}
		}
	}
	if len(clusters[1].HistoryLinks) != 1 || clusters[1].HistoryLinks[0].Kind != "briefing" || clusters[1].HistoryLinks[0].ID != "brf_20261212_old1" {
		t.Fatalf("expected prior briefing recall on cluster 1, got %+v", clusters[1].HistoryLinks)
	}
}

func TestBriefingBatchedScoringSchemaRepairAndCacheHit(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	now := time.Date(2026, 12, 26, 8, 30, 0, 0, time.UTC)
	srv.nowFn = func() time.Time { return now }

	// Seed 12 Viral Vault items inside 24h window -> 2 batches (10 + 2)
	for i := 1; i <= 12; i++ {
		it := viral.Item{
			ID:          fmt.Sprintf("v_batch_%02d", i),
			Title:       fmt.Sprintf("高密度AI工作流实测案例 #%02d", i),
			Summary:     fmt.Sprintf("包含真实步骤与数据的案例 %02d", i),
			RawText:     fmt.Sprintf("详细正文内容 #%02d，记录实验耗时和收益。", i),
			Platform:    []string{"xiaohongshu", "douyin", "wechat_article"}[i%3],
			AuthorName:  fmt.Sprintf("博主%d", i),
			SourceURL:   fmt.Sprintf("https://example.com/item/%02d", i),
			Tags:        []string{"AI", "效率"},
			Metrics:     viral.Metrics{Likes: int64(500 + i*100), Comments: int64(20 + i)},
			PublishedAt: now.Add(-time.Duration(i) * time.Hour).Format(time.RFC3339),
			CapturedAt:  now.Add(-time.Duration(i) * time.Hour).Format(time.RFC3339),
			UpdatedAt:   now.Add(-time.Duration(i) * time.Hour).Format(time.RFC3339),
		}
		raw, _ := json.Marshal(it)
		_ = srv.DB.PutDoc(&store.Doc{
			Kind:      "viral",
			ID:        it.ID,
			Name:      it.Title,
			Data:      raw,
			CreatedAt: it.CapturedAt,
			UpdatedAt: it.UpdatedAt,
		})
	}
	srv.invalidateViralCache()

	var scoreCalls atomic.Int32
	var repairCalls atomic.Int32
	var clusterCalls atomic.Int32

	srv.briefingChatFn = func(ctx context.Context, req hostChatRequest) (map[string]any, error) {
		userMsg := asString(req.Messages[len(req.Messages)-1].Content)
		if strings.Contains(req.System, "事件去重编辑") {
			clusterCalls.Add(1)
			return map[string]any{"text": `{"groups": []}`, "model": "mock-gpt"}, nil
		}
		if strings.Contains(req.System, "JSON Schema 修复器") {
			repairCalls.Add(1)
			// Extract itemKeys from repair prompt and emit clean JSON
			keys := extractItemKeysFromPrompt(userMsg)
			return map[string]any{"text": buildMockScoresJSON(keys, 8.2), "model": "mock-gpt"}, nil
		}
		callNum := scoreCalls.Add(1)
		if callNum == 1 {
			// Intentionally return malformed JSON on batch 1 to exercise 1x repair retry!
			return map[string]any{"text": `BROKEN_JSON_OUTPUT_NO_BRACES`, "model": "mock-gpt"}, nil
		}
		keys := extractItemKeysFromUserPrompt(userMsg)
		return map[string]any{"text": buildMockScoresJSON(keys, 7.8), "model": "mock-gpt"}, nil
	}

	cfg := defaultBriefingSettings()
	cfg.Sources = []string{"vault"}
	cfg.MaxItems = 10
	cfg.MaxPerPlatform = 4

	// Run 1: scores 12 items in 2 batches (10 + 2), triggers 1 repair retry on batch 1
	run1, err := srv.runBriefingPipeline(context.Background(), "brf_run1", now, cfg, false, false)
	if err != nil {
		t.Fatalf("run1 failed: %v", err)
	}
	if scoreCalls.Load() != 2 {
		t.Fatalf("expected 2 scoring batch calls (10+2), got %d", scoreCalls.Load())
	}
	if repairCalls.Load() != 1 {
		t.Fatalf("expected 1 schema repair retry, got %d", repairCalls.Load())
	}
	if run1.Stats.LLMScored != 12 || run1.Stats.CachedHits != 0 {
		t.Fatalf("expected llmScored=12 cachedHits=0, got %+v", run1.Stats)
	}
	if len(run1.Clusters) != 10 {
		t.Fatalf("expected 10 clusters (maxItems=10), got %d", len(run1.Clusters))
	}
	if !strings.Contains(run1.Markdown, "# 2026-12-26 每日创作简报") {
		t.Fatalf("unexpected markdown header: %s", run1.Markdown)
	}

	// Run 2: identical content & profile -> 0 LLM scoring calls, 12 cache hits!
	scoreCalls.Store(0)
	repairCalls.Store(0)
	run2, err := srv.runBriefingPipeline(context.Background(), "brf_run2", now.Add(time.Minute), cfg, false, false)
	if err != nil {
		t.Fatalf("run2 failed: %v", err)
	}
	if scoreCalls.Load() != 0 || repairCalls.Load() != 0 {
		t.Fatalf("expected 0 LLM scoring calls on second run, got score=%d repair=%d", scoreCalls.Load(), repairCalls.Load())
	}
	if run2.Stats.CachedHits != 12 || run2.Stats.LLMScored != 0 {
		t.Fatalf("expected cachedHits=12 llmScored=0, got %+v", run2.Stats)
	}

	// Mutating 1 item's content invalidates ONLY that item's cache entry
	doc, err := srv.DB.GetDoc("viral", "v_batch_01")
	if err != nil {
		t.Fatal(err)
	}
	var mutated viral.Item
	_ = json.Unmarshal(doc.Data, &mutated)
	mutated.RawText += " 新增关键实测数据！"
	mBytes, _ := json.Marshal(mutated)
	_ = srv.DB.PutDoc(&store.Doc{
		Kind:      "viral",
		ID:        mutated.ID,
		Name:      mutated.Title,
		Data:      mBytes,
		CreatedAt: mutated.CapturedAt,
		UpdatedAt: now.Add(2 * time.Minute).Format(time.RFC3339),
	})
	srv.invalidateViralCache()

	run3, err := srv.runBriefingPipeline(context.Background(), "brf_run3", now.Add(2*time.Minute), cfg, false, false)
	if err != nil {
		t.Fatalf("run3 failed: %v", err)
	}
	if run3.Stats.CachedHits != 11 || run3.Stats.LLMScored != 1 {
		t.Fatalf("expected 11 cache hits + 1 re-scored after content change, got %+v", run3.Stats)
	}
}

func extractItemKeysFromUserPrompt(prompt string) []string {
	var keys []string
	for _, line := range strings.Split(prompt, "\n") {
		if idx := strings.Index(line, `itemKey="`); idx >= 0 {
			rest := line[idx+len(`itemKey="`):]
			if end := strings.IndexByte(rest, '"'); end > 0 {
				keys = append(keys, rest[:end])
			}
		}
	}
	return keys
}

func extractItemKeysFromPrompt(prompt string) []string {
	for _, line := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(line, "合法 itemKey 列表：") {
			raw := strings.TrimPrefix(line, "合法 itemKey 列表：")
			parts := strings.Split(raw, ",")
			var out []string
			for _, p := range parts {
				if s := strings.TrimSpace(p); s != "" {
					out = append(out, s)
				}
			}
			return out
		}
	}
	return nil
}

func buildMockScoresJSON(keys []string, score float64) string {
	type item struct {
		ItemKey string   `json:"itemKey"`
		Score   float64  `json:"score"`
		Summary string   `json:"summary"`
		Reason  string   `json:"reason"`
		Angle   string   `json:"angle"`
		Tags    []string `json:"tags"`
	}
	items := make([]item, 0, len(keys))
	for _, k := range keys {
		items = append(items, item{
			ItemKey: k,
			Score:   score,
			Summary: "精炼核心事实摘要",
			Reason:  "具备一手数据与清晰可复刻结构",
			Angle:   "拆成三步实操图解卡片",
			Tags:    []string{"AI", "实测"},
		})
	}
	b, _ := json.Marshal(map[string]any{"items": items})
	return string(b)
}

func TestBriefingAllRESTHandlersExportFeedbackAndScheduler(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	vaultDir := filepath.Join(t.TempDir(), "vault")
	_ = os.MkdirAll(vaultDir, 0o755)
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.ArticleVaultDir = vaultDir
		st.ArticleVaultDirs = []string{vaultDir}
		return nil
	})

	now := time.Date(2026, 12, 26, 8, 5, 0, 0, time.Local)
	srv.nowFn = func() time.Time { return now }

	// Seed a TopicEditor + 2 Viral Vault items
	ed := &TopicEditorDoc{
		ID:       "te_api_1",
		Name:     "小红书爆款主编",
		Platform: "xiaohongshu",
		Niche:    "设计工具",
		Version:  1,
	}
	if err := srv.saveTopicEditor(ed); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		it := viral.Item{
			ID:          fmt.Sprintf("v_api_%d", i),
			Title:       fmt.Sprintf("实战设计工具案例 %d", i),
			Summary:     "包含完整参数和对比图",
			RawText:     "真实踩坑记录与参数模板",
			Platform:    "xiaohongshu",
			AuthorName:  "设计师小王",
			SourceURL:   fmt.Sprintf("https://xhs.com/api/%d", i),
			Tags:        []string{"设计", "工具"},
			Metrics:     viral.Metrics{Likes: int64(800 * i), Comments: int64(35 * i)},
			PublishedAt: now.Add(-2 * time.Hour).UTC().Format(time.RFC3339),
			CapturedAt:  now.Add(-2 * time.Hour).UTC().Format(time.RFC3339),
			UpdatedAt:   now.Add(-2 * time.Hour).UTC().Format(time.RFC3339),
		}
		raw, _ := json.Marshal(it)
		_ = srv.DB.PutDoc(&store.Doc{
			Kind:      "viral",
			ID:        it.ID,
			Name:      it.Title,
			Data:      raw,
			CreatedAt: it.CapturedAt,
			UpdatedAt: it.UpdatedAt,
		})
	}
	srv.invalidateViralCache()

	// 1. GET /api/briefing/latest (empty state)
	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/briefing/latest", nil)
	if rr.Code != 200 {
		t.Fatalf("latest failed: %d %s", rr.Code, rr.Body.String())
	}
	var latestEmpty struct {
		OK              bool                   `json:"ok"`
		Run             *BriefingRun           `json:"run"`
		RecentRuns      []BriefingRunSummary   `json:"recentRuns"`
		Profiles        []BriefingProfileMeta  `json:"profiles"`
		Editors         []BriefingEditorOption `json:"editors"`
		Settings        BriefingSettings       `json:"settings"`
		RunningJob      *BriefingJobProgress   `json:"runningJob"`
		HasLocalSources bool                   `json:"hasLocalSources"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &latestEmpty); err != nil {
		t.Fatalf("decode latest: %v", err)
	}
	if !latestEmpty.OK || latestEmpty.Run != nil || len(latestEmpty.Profiles) != 3 || len(latestEmpty.Editors) != 1 || !latestEmpty.HasLocalSources {
		t.Fatalf("unexpected initial latest response: %+v", latestEmpty)
	}
	if latestEmpty.Settings.AutoEnabled {
		t.Fatalf("autoEnabled must default to false")
	}

	// 2. GET & PUT /api/briefing/settings (verify explicit 0 values for maxPerPlatform & minScore persist!)
	rr = doReq(t, h, srv.Token, http.MethodPut, "/api/briefing/settings", map[string]any{
		"maxPerPlatform": 0,
		"minScore":       0,
	})
	if rr.Code != 200 {
		t.Fatalf("PUT settings (zeros) failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(t, h, srv.Token, http.MethodGet, "/api/briefing/settings", nil)
	if rr.Code != 200 {
		t.Fatalf("GET settings (zeros) failed: %d", rr.Code)
	}
	var stZeroResp struct {
		OK       bool             `json:"ok"`
		Settings BriefingSettings `json:"settings"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &stZeroResp)
	if stZeroResp.Settings.MaxPerPlatform != 0 || stZeroResp.Settings.MinScore != 0 {
		t.Fatalf("expected maxPerPlatform=0 and minScore=0 persisted, got %+v", stZeroResp.Settings)
	}

	rr = doReq(t, h, srv.Token, http.MethodPut, "/api/briefing/settings", map[string]any{
		"profileId":        "ai_tech_radar",
		"editorId":         ed.ID,
		"windowHours":      72,
		"maxItems":         8,
		"maxPerPlatform":   3,
		"minScore":         6.0,
		"sources":          []string{"vault"},
		"autoEnabled":      true,
		"autoTime":         "08:00",
		"maxNewScoreItems": 40,
	})
	if rr.Code != 200 {
		t.Fatalf("PUT settings failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(t, h, srv.Token, http.MethodGet, "/api/briefing/settings", nil)
	if rr.Code != 200 {
		t.Fatalf("GET settings failed: %d", rr.Code)
	}
	var stResp struct {
		OK       bool             `json:"ok"`
		Settings BriefingSettings `json:"settings"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &stResp)
	if stResp.Settings.ProfileID != "ai_tech_radar" || stResp.Settings.WindowHours != 72 || !stResp.Settings.AutoEnabled || stResp.Settings.MaxNewScoreItems != 40 {
		t.Fatalf("unexpected saved settings: %+v", stResp.Settings)
	}

	// 3. POST /api/briefing/generate + 409 conflict while running
	blockCh := make(chan struct{})
	startedCh := make(chan struct{}, 1)
	srv.briefingChatFn = func(ctx context.Context, req hostChatRequest) (map[string]any, error) {
		if strings.Contains(req.System, "事件去重编辑") {
			return map[string]any{"text": `{"groups": []}`, "model": "mock-gpt"}, nil
		}
		select {
		case startedCh <- struct{}{}:
		default:
		}
		<-blockCh
		keys := extractItemKeysFromUserPrompt(asString(req.Messages[len(req.Messages)-1].Content))
		return map[string]any{"text": buildMockScoresJSON(keys, 8.7), "model": "mock-gpt"}, nil
	}

	rrGen := doReq(t, h, srv.Token, http.MethodPost, "/api/briefing/generate", map[string]any{
		"sources": []string{"vault"},
	})
	if rrGen.Code != 200 {
		t.Fatalf("POST generate failed: %d %s", rrGen.Code, rrGen.Body.String())
	}
	var genResp struct {
		OK         bool                 `json:"ok"`
		RunID      string               `json:"runId"`
		Status     string               `json:"status"`
		RunningJob *BriefingJobProgress `json:"runningJob"`
	}
	_ = json.Unmarshal(rrGen.Body.Bytes(), &genResp)
	if !genResp.OK || genResp.RunID == "" || genResp.Status != "running" || genResp.RunningJob == nil {
		t.Fatalf("unexpected generate response: %+v", genResp)
	}

	// Wait until worker entered mock LLM, then assert 409 conflict
	<-startedCh
	rrConflict := doReq(t, h, srv.Token, http.MethodPost, "/api/briefing/generate", map[string]any{})
	if rrConflict.Code != 409 {
		t.Fatalf("expected 409 conflict while running, got %d %s", rrConflict.Code, rrConflict.Body.String())
	}
	var confBody struct {
		Error      string               `json:"error"`
		RunningJob *BriefingJobProgress `json:"runningJob"`
	}
	_ = json.Unmarshal(rrConflict.Body.Bytes(), &confBody)
	if confBody.RunningJob == nil || confBody.RunningJob.RunID != genResp.RunID {
		t.Fatalf("expected runningJob in 409 response, got %+v", confBody)
	}

	// Unblock worker and wait for completion
	close(blockCh)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if srv.briefingRunningJob() == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if srv.briefingRunningJob() != nil {
		t.Fatalf("briefing job did not finish within deadline")
	}

	// 4. GET /api/briefing/list & GET /api/briefing/{id}
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/briefing/list?limit=14", nil)
	if rrList.Code != 200 {
		t.Fatalf("list failed: %d", rrList.Code)
	}
	var listResp struct {
		OK   bool                 `json:"ok"`
		Runs []BriefingRunSummary `json:"runs"`
	}
	_ = json.Unmarshal(rrList.Body.Bytes(), &listResp)
	if len(listResp.Runs) != 1 || listResp.Runs[0].ID != genResp.RunID || listResp.Runs[0].ClusterCount != 2 {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	rrGet := doReq(t, h, srv.Token, http.MethodGet, "/api/briefing/"+genResp.RunID, nil)
	if rrGet.Code != 200 {
		t.Fatalf("GET by id failed: %d %s", rrGet.Code, rrGet.Body.String())
	}
	var getResp struct {
		OK  bool        `json:"ok"`
		Run BriefingRun `json:"run"`
	}
	_ = json.Unmarshal(rrGet.Body.Bytes(), &getResp)
	if len(getResp.Run.Clusters) != 2 {
		t.Fatalf("expected 2 clusters, got %+v", getResp.Run.Clusters)
	}
	firstCluster := getResp.Run.Clusters[0]

	// 5. POST /api/briefing/feedback + persistence onto GET latest / GET {id} + syncToEditor
	rrFb := doReq(t, h, srv.Token, http.MethodPost, "/api/briefing/feedback", map[string]any{
		"itemKey":      firstCluster.PrimaryItemKey,
		"title":        firstCluster.Title,
		"platform":     firstCluster.PrimaryPlatform,
		"verdict":      "up",
		"tags":         []string{"工具"},
		"reason":       "很实用",
		"editorId":     ed.ID,
		"syncToEditor": true,
	})
	if rrFb.Code != 200 {
		t.Fatalf("feedback failed: %d %s", rrFb.Code, rrFb.Body.String())
	}

	// Verify feedback merged onto GET /api/briefing/{id} and GET /api/briefing/latest
	rrGetAfter := doReq(t, h, srv.Token, http.MethodGet, "/api/briefing/"+genResp.RunID, nil)
	_ = json.Unmarshal(rrGetAfter.Body.Bytes(), &getResp)
	if getResp.Run.Clusters[0].Feedback != "up" {
		t.Fatalf("expected persisted feedback='up' merged onto cluster, got %q", getResp.Run.Clusters[0].Feedback)
	}
	samples := srv.listTopicSamplesForEditor(ed.ID)
	if len(samples) != 1 || !samples[0].IsPositive || samples[0].SourceID != firstCluster.PrimaryItemKey {
		t.Fatalf("expected feedback synced to Topic Editor sample, got %+v", samples)
	}
	// Flipping feedback up -> down with syncToEditor updates Topic Editor counters accurately
	rrFlip := doReq(t, h, srv.Token, http.MethodPost, "/api/briefing/feedback", map[string]any{
		"itemKey":      firstCluster.PrimaryItemKey,
		"title":        firstCluster.Title,
		"platform":     firstCluster.PrimaryPlatform,
		"verdict":      "down",
		"reason":       "后来觉得不够深",
		"editorId":     ed.ID,
		"syncToEditor": true,
	})
	if rrFlip.Code != 200 {
		t.Fatalf("flip feedback failed: %d", rrFlip.Code)
	}
	updatedEd, err := srv.loadTopicEditor(ed.ID)
	if err != nil {
		t.Fatalf("loadTopicEditor: %v", err)
	}
	if updatedEd.PositiveCount != 0 || updatedEd.NegativeCount != 1 || updatedEd.FeedbackSinceCompile != 2 {
		t.Fatalf("expected editor counters pos=0 neg=1 fb=2 after polarity flip, got pos=%d neg=%d fb=%d",
			updatedEd.PositiveCount, updatedEd.NegativeCount, updatedEd.FeedbackSinceCompile)
	}

	// Clear feedback
	rrClear := doReq(t, h, srv.Token, http.MethodPost, "/api/briefing/feedback", map[string]any{
		"itemKey": firstCluster.PrimaryItemKey,
		"verdict": "clear",
	})
	if rrClear.Code != 200 {
		t.Fatalf("clear feedback failed: %d", rrClear.Code)
	}
	rrGetCleared := doReq(t, h, srv.Token, http.MethodGet, "/api/briefing/"+genResp.RunID, nil)
	_ = json.Unmarshal(rrGetCleared.Body.Bytes(), &getResp)
	if getResp.Run.Clusters[0].Feedback != "" {
		t.Fatalf("expected cleared feedback '', got %q", getResp.Run.Clusters[0].Feedback)
	}

	// 6. POST /api/briefing/{id}/export-article (full daily briefing & single cluster)
	rrExpFull := doReq(t, h, srv.Token, http.MethodPost, "/api/briefing/"+genResp.RunID+"/export-article", map[string]any{
		"clusterId": "",
	})
	if rrExpFull.Code != 200 {
		t.Fatalf("export full failed: %d %s", rrExpFull.Code, rrExpFull.Body.String())
	}
	var expFull struct {
		OK    bool   `json:"ok"`
		Path  string `json:"path"`
		Title string `json:"title"`
	}
	_ = json.Unmarshal(rrExpFull.Body.Bytes(), &expFull)
	if !expFull.OK || !strings.HasPrefix(expFull.Path, "2026-12/2026-12-26-") {
		t.Fatalf("unexpected full export path: %+v", expFull)
	}
	fullBytes, err := os.ReadFile(filepath.Join(vaultDir, filepath.FromSlash(expFull.Path)))
	if err != nil || !strings.Contains(string(fullBytes), "每日创作简报") {
		t.Fatalf("exported full briefing file missing or invalid: err=%v", err)
	}

	rrExpOne := doReq(t, h, srv.Token, http.MethodPost, "/api/briefing/"+genResp.RunID+"/export-article", map[string]any{
		"clusterId": firstCluster.ID,
	})
	if rrExpOne.Code != 200 {
		t.Fatalf("export cluster failed: %d %s", rrExpOne.Code, rrExpOne.Body.String())
	}
	var expOne struct {
		OK    bool   `json:"ok"`
		Path  string `json:"path"`
		Title string `json:"title"`
	}
	_ = json.Unmarshal(rrExpOne.Body.Bytes(), &expOne)
	oneBytes, err := os.ReadFile(filepath.Join(vaultDir, filepath.FromSlash(expOne.Path)))
	if err != nil || !strings.Contains(string(oneBytes), "## 正文起稿区") {
		t.Fatalf("exported cluster starter file missing or invalid: err=%v", err)
	}

	// 7. Scheduler: already has completed run for 2026-12-26 -> should NOT trigger
	if triggered := srv.maybeTriggerScheduledBriefing(context.Background()); triggered {
		t.Fatalf("scheduler should skip when today's run is already done")
	}
	// Advance clock to next day before autoTime (07:30 < 08:00) -> should NOT trigger
	srv.nowFn = func() time.Time { return time.Date(2026, 12, 27, 7, 30, 0, 0, time.Local) }
	if triggered := srv.maybeTriggerScheduledBriefing(context.Background()); triggered {
		t.Fatalf("scheduler should skip before autoTime")
	}
	// Advance clock to next day >= autoTime (08:01) with 72h window still having candidates -> SHOULD trigger!
	srv.nowFn = func() time.Time { return time.Date(2026, 12, 27, 8, 1, 0, 0, time.Local) }
	if triggered := srv.maybeTriggerScheduledBriefing(context.Background()); !triggered {
		t.Fatalf("expected scheduler to trigger on next day >= autoTime")
	}
	// Wait for scheduled run to finish cleanly before TempDir cleanup
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if srv.briefingRunningJob() == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
}
