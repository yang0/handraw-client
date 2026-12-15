package viral

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/store"
)

func TestExtractURLFromAppShareCopy(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "douyin share text",
			in:   "5.38 复制打开抖音，看看【野生Prompt君的作品】AI提示词框架拆解 https://v.douyin.com/s8xHJrKEdZo/ 复制此链接，打开Dou音搜索！",
			want: "https://v.douyin.com/s8xHJrKEdZo/",
		},
		{
			name: "xhs share text with punctuation",
			in:   "普通人也能做概念设定！ http://xhslink.com/a/AbCdEf123，复制本条信息打开【小红书】App查看！",
			want: "http://xhslink.com/a/AbCdEf123",
		},
		{
			name: "bilibili b23 share",
			in:   "【硬核拆解爆款结构】 https://b23.tv/abcXYZ1",
			want: "https://b23.tv/abcXYZ1",
		},
		{
			name: "wechat channels share",
			in:   "https://weixin.qq.com/sph/AxieVeRf5Q。",
			want: "https://weixin.qq.com/sph/AxieVeRf5Q",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractURLFromText(tc.in); got != tc.want {
				t.Fatalf("ExtractURLFromText() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseXiaohongshuNoteHTML(t *testing.T) {
	htmlDoc := `<html><head></head><body><script>window.__INITIAL_STATE__={"note":{"noteDetailMap":{"66ab12345":{"note":{"title":"手绘风分镜实战","desc":"三步拆解爆款图文结构\n#手绘视觉[话题]# #内容运营[话题]#","type":"normal","time":1734000000000,"user":{"nickname":"手绘研究所","avatar":"https://sns-avatar-qc.xhscdn.com/ava.jpg"},"imageList":[{"urlDefault":"https://sns-webpic-qc.xhscdn.com/20261215/aaa/img1!nd_dft"},{"urlDefault":"https://sns-webpic-qc.xhscdn.com/20261215/bbb/img2!nd_dft"}],"tagList":[{"name":"手绘视觉"},{"name":"爆款拆解"}],"interactInfo":{"likedCount":"1.2万","collectedCount":"3500","commentCount":"218","shareCount":"96"},"extra":undefined}}}}}</script></body></html>`

	rep, err := ParseXiaohongshuNoteHTML(htmlDoc, "https://www.xiaohongshu.com/explore/66ab12345?xsec_token=tok123&utm_source=copy")
	if err != nil {
		t.Fatalf("ParseXiaohongshuNoteHTML failed: %v", err)
	}
	if rep.Title != "手绘风分镜实战" {
		t.Fatalf("unexpected title: %q", rep.Title)
	}
	if rep.AuthorName != "手绘研究所" || rep.AuthorAvatar == "" {
		t.Fatalf("unexpected author: name=%q avatar=%q", rep.AuthorName, rep.AuthorAvatar)
	}
	if len(rep.MediaURLs) != 2 || rep.CoverURL != rep.MediaURLs[0] {
		t.Fatalf("expected 2 images, got %+v", rep.MediaURLs)
	}
	if rep.Metrics == nil || rep.Metrics.Likes != 12000 || rep.Metrics.Collects != 3500 || rep.Metrics.Comments != 218 {
		t.Fatalf("unexpected metrics: %+v", rep.Metrics)
	}
	if !strings.Contains(rep.SourceURL, "xsec_token=tok123") || strings.Contains(rep.SourceURL, "utm_source") {
		t.Fatalf("expected xsec_token preserved and utm stripped: %q", rep.SourceURL)
	}

	// Blocked/404 page must return error so caller can fall back to Chrome extension.
	if _, err := ParseXiaohongshuNoteHTML(`<html><body>当前笔记暂时无法浏览</body></html>`, "https://www.xiaohongshu.com/explore/66ab12345"); err == nil {
		t.Fatalf("expected error on XHS 404/login wall")
	}
}

func TestParseDouyinShareHTML(t *testing.T) {
	htmlDoc := `<html><body><script>window._ROUTER_DATA = {"loaderData":{"video_(id)/page":{"videoInfoRes":{"item_list":[{"desc":"AI 提示词工程完整拆解 #AI工具 #效率","create_time":1734000000,"author":{"nickname":"野生Prompt君","avatar_thumb":{"url_list":["https://p3-pc.douyinpic.com/ava.jpeg"]}},"video":{"duration":68000,"origin_cover":{"url_list":["https://p3-pc.douyinpic.com/cov.jpeg"]},"play_addr":{"url_list":["https://aweme.snssdk.com/aweme/v1/playwm/?video_id=v01"]}},"text_extra":[{"hashtag_name":"AI工具"},{"hashtag_name":"效率"}],"statistics":{"play_count":150000,"digg_count":8400,"collect_count":2100,"comment_count":320,"share_count":610}}]}}}};</script></body></html>`

	rep, err := ParseDouyinShareHTML(htmlDoc, "https://www.douyin.com/video/7400000000000000001")
	if err != nil {
		t.Fatalf("ParseDouyinShareHTML failed: %v", err)
	}
	if rep.AuthorName != "野生Prompt君" || !strings.Contains(rep.Title, "AI 提示词工程") {
		t.Fatalf("unexpected title/author: title=%q author=%q", rep.Title, rep.AuthorName)
	}
	if !strings.Contains(rep.VideoURL, "/play/") || strings.Contains(rep.VideoURL, "/playwm/") {
		t.Fatalf("expected playwm upgraded to play: %q", rep.VideoURL)
	}
	if rep.Metrics == nil || rep.Metrics.Likes != 8400 || rep.Metrics.Collects != 2100 || rep.Metrics.DurationSec != 68 {
		t.Fatalf("unexpected metrics: %+v", rep.Metrics)
	}
	if len(rep.Tags) != 2 {
		t.Fatalf("expected 2 tags, got %v", rep.Tags)
	}
}

func TestManualIngestAccountExcludedFromRadarFeed(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "manual_ingest.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := NewRadarService(db, nil, nil, nil, nil)
	savedID := ""
	svc.SetOnDeepFetchDone(func(p *RadarPost) string {
		if p.AuthorName != "小红书创作者" {
			t.Errorf("expected AuthorName propagated to onDeepFetchDone, got %q", p.AuthorName)
		}
		savedID = "vh_from_manual"
		return savedID
	})

	post, err := svc.UpsertManualIngestPost(RadarPost{
		Platform:  PlatformXiaohongshu,
		Title:     "正在抓取链接内容…",
		SourceURL: "https://www.xiaohongshu.com/explore/66ab1234567890abcdef3333?xsec_token=t1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if post.AccountID != ManualIngestAccountID {
		t.Fatalf("expected ManualIngestAccountID, got %q", post.AccountID)
	}
	// Must NOT pollute Radar waterfall or stats.
	if listed := svc.ListPosts(RadarListQuery{Limit: 20}); listed.Total != 0 {
		t.Fatalf("manual ingest post must not appear in radar feed, got total=%d", listed.Total)
	}
	if st := svc.Stats(); st.TotalPosts != 0 {
		t.Fatalf("manual ingest post must not count in radar stats, got %d", st.TotalPosts)
	}

	job, _, err := svc.StartDeepFetch(post.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if task := svc.NextDeepFetchWorkerTask("1.3.2"); task == nil || task.JobID != job.ID {
		t.Fatalf("expected leased task, got %+v", task)
	}
	updated, err := svc.ReportDeepFetchWorkerResult(DeepFetchWorkerReport{
		JobID:        job.ID,
		PostID:       post.ID,
		Status:       RadarStatusOK,
		Title:        "真实小红书标题",
		AuthorName:   "小红书创作者",
		AuthorAvatar: "https://example.com/ava.jpg",
		FullText:     "完整正文内容",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "真实小红书标题" || updated.AuthorName != "小红书创作者" || updated.SavedViralID != "vh_from_manual" {
		t.Fatalf("unexpected updated post: %+v", updated)
	}
}
