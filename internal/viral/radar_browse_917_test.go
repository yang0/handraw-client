package viral

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

func TestRadarListPostsSearchFiltersSortAndAccountEnrichment_917(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "radar-917.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	now := time.Now().UTC()

	accA := RadarAccount{
		ID:             "acc_a",
		Platform:       PlatformXiaohongshu,
		Engine:         RadarEngineExtension,
		ProfileURL:     "https://www.xiaohongshu.com/user/profile/a",
		PlatformUserID: "a",
		Name:           "低粉黑马博主",
		Followers:      4200,
		Group:          "AI工具",
		Enabled:        true,
		Status:         RadarStatusOK,
		LearnTags:      []string{"学封面", "学钩子"},
		CreatedAt:      now.Format(time.RFC3339),
		UpdatedAt:      now.Format(time.RFC3339),
	}
	accB := RadarAccount{
		ID:             "acc_b",
		Platform:       PlatformDouyin,
		Engine:         RadarEngineExtension,
		ProfileURL:     "https://www.douyin.com/user/b",
		PlatformUserID: "b",
		Name:           "视频拆解号",
		Followers:      85000,
		Group:          "商业认知",
		Enabled:        true,
		Status:         RadarStatusOK,
		LearnTags:      []string{"学分镜"},
		CreatedAt:      now.Format(time.RFC3339),
		UpdatedAt:      now.Format(time.RFC3339),
	}
	if err := svc.saveAccount(&accA); err != nil {
		t.Fatalf("save accA: %v", err)
	}
	if err := svc.saveAccount(&accB); err != nil {
		t.Fatalf("save accB: %v", err)
	}

	posts := []RadarPost{
		{
			ID:           "p_note_full",
			CanonicalKey: "xhs:note1",
			AccountID:    accA.ID,
			Platform:     PlatformXiaohongshu,
			AuthorName:   accA.Name,
			Group:        accA.Group,
			ContentType:  ContentNote,
			Title:        "普通标题一",
			Summary:      "简短摘要",
			FullText:     "正文深度揭秘提示词工程三步法",
			SourceURL:    "https://www.xiaohongshu.com/explore/note1",
			PublishedAt:  now.Add(-3 * time.Hour).Format(time.RFC3339),
			FetchedAt:    now.Format(time.RFC3339),
			Tags:         []string{"小红书增长", "封面公式"},
			Metrics:      Metrics{Likes: 1200, Views: 15000, Comments: 88}, // Followers==0 -> should backfill from accA (4200)
			SavedViralID: "vh_already_saved",
		},
		{
			ID:           "p_video_unsaved",
			CanonicalKey: "dy:vid1",
			AccountID:    accB.ID,
			Platform:     PlatformDouyin,
			AuthorName:   accB.Name,
			Group:        accB.Group,
			ContentType:  ContentVideo,
			Title:        "普通标题二",
			Summary:      "视频简介",
			SourceURL:    "https://www.douyin.com/video/7400000000000000010",
			PublishedAt:  now.Add(-2 * time.Hour).Format(time.RFC3339),
			FetchedAt:    now.Format(time.RFC3339),
			TopComments:  []RadarComment{{Author: "网友甲", Content: "求这个剪映模板链接", Likes: 99}},
			Metrics:      Metrics{Likes: 5600, Views: 90000, Comments: 410, Followers: 99999}, // explicit followers preserved
		},
		{
			ID:           "p_article_unsaved",
			CanonicalKey: "wx:art1",
			AccountID:    accA.ID,
			Platform:     PlatformWechatArticle,
			AuthorName:   accA.Name,
			Group:        accA.Group,
			ContentType:  ContentArticle,
			Title:        "公众号深度长文",
			Summary:      "长文摘要",
			FullText:     "完整万字行业复盘报告",
			SourceURL:    "https://mp.weixin.qq.com/s/abcdef12345678",
			PublishedAt:  now.Add(-1 * time.Hour).Format(time.RFC3339),
			FetchedAt:    now.Format(time.RFC3339),
			Metrics:      Metrics{Likes: 800, Views: 100000, Comments: 620},
		},
	}
	for i := range posts {
		if err := svc.savePost(&posts[i]); err != nil {
			t.Fatalf("save post %s: %v", posts[i].ID, err)
		}
	}

	// 1. AccountLearnTags enrichment & Followers backfill + AccountCounts facet (#937)
	allRes := svc.ListPosts(RadarListQuery{Limit: 20})
	if allRes.Total != 3 {
		t.Fatalf("expected 3 posts, got %d", allRes.Total)
	}
	if allRes.AccountCounts[accA.ID] != 2 || allRes.AccountCounts[accB.ID] != 1 {
		t.Fatalf("expected accountCounts accA=2 accB=1, got %+v", allRes.AccountCounts)
	}
	if byAcc := svc.ListPosts(RadarListQuery{AccountID: accB.ID, Limit: 20}); byAcc.Total != 1 || byAcc.Posts[0].ID != "p_video_unsaved" {
		t.Fatalf("expected accountId filter for accB to return p_video_unsaved, got total=%d posts=%+v", byAcc.Total, byAcc.Posts)
	}
	byID := map[string]RadarPost{}
	for _, p := range allRes.Posts {
		byID[p.ID] = p
	}
	if !reflect.DeepEqual(byID["p_note_full"].AccountLearnTags, []string{"学封面", "学钩子"}) {
		t.Fatalf("expected AccountLearnTags from accA, got %+v", byID["p_note_full"].AccountLearnTags)
	}
	if byID["p_note_full"].Metrics.Followers != 4200 {
		t.Fatalf("expected followers backfilled to 4200, got %d", byID["p_note_full"].Metrics.Followers)
	}
	if byID["p_video_unsaved"].Metrics.Followers != 99999 {
		t.Fatalf("expected explicit followers 99999 preserved, got %d", byID["p_video_unsaved"].Metrics.Followers)
	}
	if !reflect.DeepEqual(byID["p_video_unsaved"].AccountLearnTags, []string{"学分镜"}) {
		t.Fatalf("expected AccountLearnTags from accB, got %+v", byID["p_video_unsaved"].AccountLearnTags)
	}

	// 2. Expanded search: FullText, Tags, TopComments
	if r := svc.ListPosts(RadarListQuery{Query: "提示词工程三步法"}); r.Total != 1 || r.Posts[0].ID != "p_note_full" {
		t.Fatalf("expected FullText search hit p_note_full, got %+v", r.Posts)
	}
	if r := svc.ListPosts(RadarListQuery{Query: "封面公式"}); r.Total != 1 || r.Posts[0].ID != "p_note_full" {
		t.Fatalf("expected Tags search hit p_note_full, got %+v", r.Posts)
	}
	if r := svc.ListPosts(RadarListQuery{Query: "剪映模板链接"}); r.Total != 1 || r.Posts[0].ID != "p_video_unsaved" {
		t.Fatalf("expected TopComments search hit p_video_unsaved, got %+v", r.Posts)
	}

	// 3. Filters: contentType (video / image / article), hasFullText, unsaved
	if r := svc.ListPosts(RadarListQuery{ContentType: "video"}); r.Total != 1 || r.Posts[0].ID != "p_video_unsaved" {
		t.Fatalf("expected video filter -> p_video_unsaved, got %+v", r.Posts)
	}
	if r := svc.ListPosts(RadarListQuery{ContentType: "image"}); r.Total != 1 || r.Posts[0].ID != "p_note_full" {
		t.Fatalf("expected image filter (note/gallery) -> p_note_full, got %+v", r.Posts)
	}
	if r := svc.ListPosts(RadarListQuery{ContentType: "article"}); r.Total != 1 || r.Posts[0].ID != "p_article_unsaved" {
		t.Fatalf("expected article filter -> p_article_unsaved, got %+v", r.Posts)
	}
	if r := svc.ListPosts(RadarListQuery{HasFullText: true}); r.Total != 2 {
		t.Fatalf("expected hasFullText -> 2 posts, got %d", r.Total)
	}
	if r := svc.ListPosts(RadarListQuery{Unsaved: true}); r.Total != 2 {
		t.Fatalf("expected unsaved -> 2 posts, got %d", r.Total)
	}
	if r := svc.ListPosts(RadarListQuery{HasFullText: true, Unsaved: true}); r.Total != 1 || r.Posts[0].ID != "p_article_unsaved" {
		t.Fatalf("expected hasFullText+unsaved -> p_article_unsaved, got %+v", r.Posts)
	}

	// 4. Sort: likes, views, comments
	if r := svc.ListPosts(RadarListQuery{SortBy: "likes"}); r.Posts[0].ID != "p_video_unsaved" || r.Posts[1].ID != "p_note_full" || r.Posts[2].ID != "p_article_unsaved" {
		t.Fatalf("unexpected likes sort order: %v, %v, %v", r.Posts[0].ID, r.Posts[1].ID, r.Posts[2].ID)
	}
	if r := svc.ListPosts(RadarListQuery{SortBy: "views"}); r.Posts[0].ID != "p_article_unsaved" || r.Posts[1].ID != "p_video_unsaved" || r.Posts[2].ID != "p_note_full" {
		t.Fatalf("unexpected views sort order: %v, %v, %v", r.Posts[0].ID, r.Posts[1].ID, r.Posts[2].ID)
	}
	if r := svc.ListPosts(RadarListQuery{SortBy: "comments"}); r.Posts[0].ID != "p_article_unsaved" || r.Posts[1].ID != "p_video_unsaved" || r.Posts[2].ID != "p_note_full" {
		t.Fatalf("unexpected comments sort order: %v, %v, %v", r.Posts[0].ID, r.Posts[1].ID, r.Posts[2].ID)
	}
}

func TestUpsertRankPostPreservesCloudMetadata_917(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "rank-meta-917.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	p, err := svc.UpsertRankPost(RadarPost{
		ID:          "rank_1",
		Platform:    PlatformXiaohongshu,
		ContentType: ContentNote,
		Title:       "低粉黑马笔记",
		SourceURL:   "https://www.xiaohongshu.com/explore/66ab00001111222233334444",
		CoverURL:    "https://img.example.com/cover.jpg",
		MediaURLs:   []string{"https://img.example.com/1.jpg", "https://img.example.com/2.jpg"},
		Rank:        3,
		GrowthPct:   285.5,
		Metrics: Metrics{
			Views:     52000,
			Likes:     4800,
			Shares:    610,
			Followers: 950,
		},
	})
	if err != nil {
		t.Fatalf("UpsertRankPost: %v", err)
	}
	if p.Metrics.Followers != 950 || p.Metrics.Shares != 610 || p.Rank != 3 || p.Metrics.Rank != 3 || p.GrowthPct != 285.5 || p.Metrics.GrowthPct != 285.5 {
		t.Fatalf("cloud metadata lost on create: %+v", p)
	}
	if len(p.MediaURLs) != 3 {
		t.Fatalf("expected 3 mediaUrls (cover + 2 media), got %+v", p.MediaURLs)
	}

	// Second upsert with additional media and higher likes merges cleanly
	p2, err := svc.UpsertRankPost(RadarPost{
		ID:        "rank_1",
		Platform:  PlatformXiaohongshu,
		SourceURL: "https://www.xiaohongshu.com/explore/66ab00001111222233334444",
		MediaURLs: []string{"https://img.example.com/3.jpg"},
		Metrics:   Metrics{Likes: 6200, Followers: 1050},
	})
	if err != nil {
		t.Fatalf("UpsertRankPost merge: %v", err)
	}
	if p2.Metrics.Followers != 1050 || p2.Metrics.Likes != 6200 || p2.Metrics.Shares != 610 || p2.Rank != 3 || p2.GrowthPct != 285.5 || len(p2.MediaURLs) != 4 {
		t.Fatalf("cloud metadata lost on merge: %+v", p2)
	}
}
