package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSiteWindvaneOrganizesEditorialBriefingAndFallbacksOffline(t *testing.T) {
	var hits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/forum/topics" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		if r.URL.Query().Get("category") != "windvane" {
			t.Errorf("expected category=windvane, got %q", r.URL.Query().Get("category"))
		}
		if r.URL.Query().Get("limit") != "20" {
			t.Errorf("expected limit=20, got %q", r.URL.Query().Get("limit"))
		}
		// Forum returns pinned digest first, followed by columns in reverse publish order (03 -> 01)
		// plus a leftover post from yesterday that should be filtered out of today's issue.
		items := []map[string]any{
			{
				"id":            "topic_digest",
				"category":      "windvane",
				"categoryLabel": "风向标",
				"pinned":        true,
				"featured":      true,
				"title":         "今日风向标 · 2026-12-10",
				"authorName":    "旺德福",
				"createdAt":     "2 小时前",
				"publishedAtMs": 1796857200000,
				"images":        []string{},
				"summary":       "采集窗口 ：2026-12-09 06:46 至 2026-12-10 06:46（覆盖 26 个社群监控源，提炼 516 条高价值信息簇、31 篇微信公众号深读、16 个开源仓库）本期篇数：2 篇单专题深度专栏 + 1 篇实战排障（共 3 篇） 今日风向速览 生图与智能体架构迎来双旗舰更新 ：社群聚焦低成本落地。",
			},
			{
				"id":            "topic_03",
				"category":      "windvane",
				"categoryLabel": "风向标",
				"title":         "[2026-12-10] 03-今日社群实战排障与技巧备忘录 · 2026-12-10",
				"authorName":    "旺德福",
				"createdAt":     "2 小时前",
				"publishedAtMs": 1796857190000,
				"images":        []string{},
				"summary":       "排障摘要",
			},
			{
				"id":            "topic_02",
				"category":      "windvane",
				"categoryLabel": "风向标",
				"title":         "[2026-12-10] 02-Gemini 4 Neon 架构升级拆解：多模态长上下文实测",
				"authorName":    "旺德福",
				"createdAt":     "2 小时前",
				"publishedAtMs": 1796857180000,
				"images":        []string{"/uploads/wv_2_a.jpg", "/uploads/wv_2_b.jpg"},
				"summary":       "架构拆解摘要",
			},
			{
				"id":            "topic_01",
				"category":      "windvane",
				"categoryLabel": "风向标",
				"title":         "[2026-12-10] 01-Nano Banana 3 正式发布与三大生图旗舰横评：定价与文字渲染实测",
				"authorName":    "旺德福",
				"createdAt":     "2 小时前",
				"publishedAtMs": 1796857170000,
				"images":        []string{"/uploads/wv_1_a.jpg"},
				"summary":       "生图横评摘要",
			},
			{
				"id":            "topic_prev_day",
				"category":      "windvane",
				"categoryLabel": "风向标",
				"title":         "[2026-12-09] 12-昨日旧刊专栏不应混入今日头版",
				"authorName":    "旺德福",
				"createdAt":     "1 天前",
				"publishedAtMs": 1796770000000,
				"images":        []string{},
				"summary":       "昨日摘要",
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "items": items})
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/site/windvane", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("windvane failed: %d %s", rr.Code, rr.Body.String())
	}
	var feed windvaneFeed
	if err := json.Unmarshal(rr.Body.Bytes(), &feed); err != nil {
		t.Fatal(err)
	}
	if feed.IssueDate != "2026-12-10" {
		t.Fatalf("expected issueDate 2026-12-10, got %q", feed.IssueDate)
	}
	if feed.IssueMeta != "26 社群 · 3 篇专栏" {
		t.Fatalf("unexpected issueMeta: %q", feed.IssueMeta)
	}
	if feed.Digest == nil || feed.Digest.ID != "topic_digest" || !feed.Digest.IsDigest {
		t.Fatalf("unexpected digest: %+v", feed.Digest)
	}
	if feed.Digest.LeadSummary != "生图与智能体架构迎来双旗舰更新：社群聚焦低成本落地。" {
		t.Fatalf("unexpected digest leadSummary: %q", feed.Digest.LeadSummary)
	}
	if len(feed.IssueStats) != 3 || feed.IssueStats[0] != "516 信息簇" || feed.IssueStats[1] != "31 篇深读" || feed.IssueStats[2] != "16 开源仓库" {
		t.Fatalf("unexpected issueStats: %+v", feed.IssueStats)
	}
	if len(feed.Columns) != 3 {
		t.Fatalf("expected 3 columns from 2026-12-10 (excluding yesterday), got %d: %+v", len(feed.Columns), feed.Columns)
	}
	// Columns must be sorted 01 -> 02 -> 03 ascending with prefixes stripped.
	if feed.Columns[0].ID != "topic_01" || feed.Columns[0].ColumnNo != "01" ||
		feed.Columns[0].CleanTitle != "Nano Banana 3 正式发布与三大生图旗舰横评" ||
		feed.Columns[0].Subtitle != "定价与文字渲染实测" {
		t.Fatalf("unexpected column 01: %+v", feed.Columns[0])
	}
	if feed.Columns[1].ID != "topic_02" || feed.Columns[1].ColumnNo != "02" || feed.Columns[1].ImageCount != 2 {
		t.Fatalf("unexpected column 02: %+v", feed.Columns[1])
	}
	if feed.Columns[2].ID != "topic_03" || feed.Columns[2].ColumnNo != "03" ||
		feed.Columns[2].CleanTitle != "今日社群实战排障与技巧备忘录" {
		t.Fatalf("unexpected column 03 (redundant trailing date should be stripped): %+v", feed.Columns[2])
	}
	if len(feed.Items) != 4 || feed.Items[0].ID != "topic_digest" || feed.Items[1].ID != "topic_01" {
		t.Fatalf("unexpected backward-compatible items ordering: %+v", feed.Items)
	}
	if feed.Digest.Href != mock.URL+"/forum/?id=topic_digest&view=topic" {
		t.Fatalf("unexpected topic href: %q", feed.Digest.Href)
	}
	if got := discoveryForumBoardLink("https://handraw-style.com", "windvane"); got != "https://forum.handraw-style.com/?category=windvane" {
		t.Fatalf("unexpected production board href: %q", got)
	}

	// Second request hits cache.
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/site/windvane", nil)
	if rr2.Code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("expected cached response (hits=%d), code=%d", hits.Load(), rr2.Code)
	}

	// Force offline with expired cache -> returns offline cached briefing cleanly.
	mock.Close()
	feed.CachedAt = time.Now().Add(-2 * windvaneCacheTTL)
	if err := srv.DB.SetKV(windvaneCacheKey, feed); err != nil {
		t.Fatal(err)
	}
	rrOff := doReq(t, h, srv.Token, http.MethodGet, "/api/site/windvane", nil)
	var offFeed windvaneFeed
	_ = json.Unmarshal(rrOff.Body.Bytes(), &offFeed)
	if !offFeed.Offline || offFeed.Digest == nil || len(offFeed.Columns) != 3 {
		t.Fatalf("expected offline fallback with cached briefing, got %+v", offFeed)
	}
}

func TestOrganizeWindvaneBriefingFallbackWithoutDigestOrPrefixes(t *testing.T) {
	raw := []windvaneTopicCard{
		{ID: "a", Title: "普通风向标讨论一", Summary: "<p>讨论内容 1</p>", PublishedAtMs: 200},
		{ID: "b", Title: "普通风向标讨论二", Summary: "讨论内容 2", PublishedAtMs: 100},
	}
	issueDate, issueMeta, issueStats, digest, cols, items := organizeWindvaneBriefing(raw)
	if len(issueStats) != 0 {
		t.Fatalf("expected empty issueStats, got %+v", issueStats)
	}
	if issueDate != "" {
		t.Fatalf("expected empty issueDate, got %q", issueDate)
	}
	if issueMeta != "2 篇专栏" {
		t.Fatalf("expected '2 篇专栏', got %q", issueMeta)
	}
	if digest != nil {
		t.Fatalf("expected nil digest, got %+v", digest)
	}
	if len(cols) != 2 || cols[0].ColumnNo != "01" || cols[0].CleanTitle != "普通风向标讨论一" || cols[0].Summary != "讨论内容 1" {
		t.Fatalf("unexpected fallback columns: %+v", cols)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
}

func TestWindvaneNormalizeTextUnescapesHTMLEntities(t *testing.T) {
	raw := "<p>AI&nbsp;&amp;&nbsp;&quot;Agent&quot;\u00a0架构升级 ：<b>效率提升&#39;3x&#39;</b>（ 实测 ）</p>"
	got := normalizeWindvaneText(raw)
	want := `AI & "Agent" 架构升级： 效率提升'3x' （实测）`
	if got != want {
		t.Fatalf("normalizeWindvaneText mismatch:\n got: %q\nwant: %q", got, want)
	}
	if strings.Contains(got, "&amp;") || strings.Contains(got, "&nbsp;") || strings.Contains(got, "&quot;") || strings.Contains(got, "&#39;") || strings.Contains(got, "\u00a0") {
		t.Fatalf("expected all HTML entities and NBSP normalized, got %q", got)
	}
}

func TestWindvaneLoadCachedFeedBehavior(t *testing.T) {
	var hits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"items": []map[string]any{
				{
					"id":            "wv_live_1",
					"title":         "[2026-12-20] 01-AI &amp; 工具链实测",
					"summary":       "<p>无损&nbsp;提取</p>",
					"publishedAtMs": time.Now().UnixMilli(),
				},
			},
		})
	}))
	defer mock.Close()

	srv, _ := setupTestServer(t, mock.URL)

	// 1. Empty cache with allowFetch=false -> returns false without any network hit
	if _, ok := srv.loadCachedWindvaneFeed(t.Context(), false); ok || hits.Load() != 0 {
		t.Fatalf("expected miss with 0 network hits when allowFetch=false, ok=%v hits=%d", ok, hits.Load())
	}

	// 2. Empty cache with allowFetch=true -> fetches bounded and caches
	feed, ok := srv.loadCachedWindvaneFeed(t.Context(), true)
	if !ok || hits.Load() != 1 || len(feed.Columns) != 1 || feed.Columns[0].CleanTitle != "AI & 工具链实测" {
		t.Fatalf("expected live fetch on allowFetch=true, ok=%v hits=%d cols=%+v", ok, hits.Load(), feed.Columns)
	}

	// 3. Subsequent call hits fresh cache with 0 additional network hits
	feed2, ok := srv.loadCachedWindvaneFeed(t.Context(), true)
	if !ok || hits.Load() != 1 || len(feed2.Columns) != 1 {
		t.Fatalf("expected fresh cache hit without network, ok=%v hits=%d", ok, hits.Load())
	}

	// 4. Offline with empty cache and allowFetch=true -> returns false cleanly
	mock.Close()
	_ = srv.DB.SetKV(windvaneCacheKey, windvaneFeed{})
	if _, ok := srv.loadCachedWindvaneFeed(t.Context(), true); ok {
		t.Fatalf("expected false when offline and cache empty")
	}
}
