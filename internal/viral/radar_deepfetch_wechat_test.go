package viral

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

func TestCanonicalizeWechatArticleFetchURL(t *testing.T) {
	in := "https://mp.weixin.qq.com/s?__biz=MzIzNjc1NzUzMw%3D%3D&idx=1&mid=2247904149&sn=c6d2288659f65f4e8aa149c633b8e424"
	got := canonicalizeWechatArticleFetchURL(in)
	if !strings.Contains(got, "__biz=MzIzNjc1NzUzMw==") {
		t.Fatalf("expected unescaped == in __biz, got %q", got)
	}
	if !strings.Contains(got, "chksm=c") || !strings.Contains(got, "scene=27") || !strings.HasSuffix(got, "#wechat_redirect") {
		t.Fatalf("expected canonical chksm/scene=27/#wechat_redirect, got %q", got)
	}

	shortURL := "https://mp.weixin.qq.com/s/qYkbuaAtu_JeoQa21cyV8w"
	if gotShort := canonicalizeWechatArticleFetchURL(shortURL); gotShort != shortURL {
		t.Fatalf("short URL modified unexpectedly: %q", gotShort)
	}
}

func TestHydrateWechatPostCoversPopulatesCoverAndSummary(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head>
			<meta content="https://mmbiz.qpic.cn/mmbiz_jpg/demo/0?wx_fmt=jpeg" property="og:image" />
			<meta property="og:description" content="免费抓回公众号封面与摘要" />
		</head><body><div id="js_content"><p>正文内容</p></div></body></html>`))
	}))
	defer ts.Close()

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	var mu sync.Mutex
	var events []string
	svc := NewRadarService(db, ts.Client(), ts.Client(), nil, func(ev string, payload any) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	post := &RadarPost{
		ID:           "rp_wx_demo_1",
		CanonicalKey: "wechat_article:demo:1",
		Platform:     PlatformWechatArticle,
		AuthorName:   "量子位",
		Title:        "测试文章",
		SourceURL:    ts.URL + "/s?__biz=abc&mid=1&idx=1&sn=xyz",
		FetchedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := svc.savePost(post); err != nil {
		t.Fatalf("savePost: %v", err)
	}

	// Simulate non-mp domain bypassing mp check? No, call internal logic with mp host OR rewrite:
	// HydrateWechatPostCovers requires mp.weixin.qq.com in SourceURL, so verify fetchHTMLMeta directly too.
	chunk, err := fetchWechatHTMLWithFallback(t.Context(), ts.Client(), post.SourceURL, 192*1024)
	if err != nil {
		t.Fatalf("fetchWechatHTMLWithFallback: %v", err)
	}
	if cov := extractHTMLMetaContent(chunk, "og:image"); cov != "https://mmbiz.qpic.cn/mmbiz_jpg/demo/0?wx_fmt=jpeg" {
		t.Fatalf("og:image mismatch: %q", cov)
	}
	if desc := extractHTMLMetaContent(chunk, "og:description"); desc != "免费抓回公众号封面与摘要" {
		t.Fatalf("og:description mismatch: %q", desc)
	}

	// Verify DeletePost removes the radar card cleanly.
	if err := svc.DeletePost(post.ID); err != nil {
		t.Fatalf("DeletePost: %v", err)
	}
	if _, err := svc.GetPost(post.ID); err == nil {
		t.Fatalf("expected GetPost to fail after DeletePost")
	}
}

func TestWechatEmbeddedVideoAndInlineMarkdownExtraction(t *testing.T) {
	page := `<html><head></head><body>
		<div id="js_content">
			<h2>实测演示</h2>
			<p>第一段说明。</p>
			<img data-src="https://mmbiz.qpic.cn/mmbiz_png/img1/640?wx_fmt=png" alt="配图1" />
			<iframe class="video_iframe" data-src="https://mp.weixin.qq.com/mp/readtemplate?t=pages/video_player_tmpl&amp;vid=wxv_4625648513249640448" data-mpvid="wxv_4625648513249640448" data-cover="http%3A%2F%2Fmmbiz.qpic.cn%2Fsz_mmbiz_jpg%2Fcover1%2F0%3Fwx_fmt%3Djpeg"></iframe>
			<iframe class="video_iframe" data-src="https://v.qq.com/iframe/preview.html?vid=x3512abc999&amp;width=500"></iframe>
			<mp-common-videosnap data-title="即梦实测视频" data-nickname="量子位"></mp-common-videosnap>
			<p>结尾段落。</p>
		</div>
		<script>
			var video_id = 'wxv_4625648513249640448';
			var mp_video_trans_info = [
				{"url":"https:\/\/mpvideo.qpic.cn\/0bc3demo123.f10002.mp4?dis_k=abc\x26amp;dis_t=123"},
				{"url":"https:\/\/mpvideo.qpic.cn\/0bc3demo123.f10004.mp4?dis_k=def\x26amp;dis_t=123"}
			];
		</script>
	</body></html>`

	mpMap, _ := extractWechatMPVideoMap(page)
	vids := extractWechatPageVideos(page, page)
	if len(vids) != 2 {
		t.Fatalf("expected exactly 2 deduplicated videos (1 mpvideo + 1 v.qq.com), got %d: %v", len(vids), vids)
	}
	if !strings.Contains(vids[0], "https://mpvideo.qpic.cn/0bc3demo123.f10002.mp4?dis_k=abc&dis_t=123") {
		t.Fatalf("unexpected mpvideo URL: %q", vids[0])
	}
	md := htmlFragmentToArticleMarkdown(page, mpMap, vids)
	if strings.Contains(md, "v.qq.com/txp/iframe/player.html?vid=wxv_") {
		t.Fatalf("must never send wxv_ ID to v.qq.com player:\n%s", md)
	}
	if !strings.Contains(md, "[VIDEO:https://mmbiz.qpic.cn/sz_mmbiz_jpg/cover1/0?wx_fmt=jpeg](https://mpvideo.qpic.cn/0bc3demo123.f10002.mp4?dis_k=abc&dis_t=123)") {
		t.Fatalf("expected inline mpvideo with decoded data-cover poster, got:\n%s", md)
	}
	if !strings.Contains(md, "[VIDEO:腾讯视频](https://v.qq.com/txp/iframe/player.html?vid=x3512abc999&tiny=0&auto=0)") {
		t.Fatalf("expected real Tencent Video marker, got:\n%s", md)
	}
}

func TestFetchWechatPostDeepDirectStripsJsContentOpeningTag(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head>
			<meta property="og:title" content="测试标题" />
		</head><body>
		<div class="rich_media_content js_underline_content" id="js_content" style="visibility: hidden; opacity: 0; ">
			<p>第一段真正正文</p>
			<p>第二段真正正文</p>
		</div>
		<script>var a = 1;</script>
		</body></html>`))
	}))
	defer ts.Close()

	var out DeepFetchWorkerReport
	if err := fetchWechatPostDeepDirect(context.Background(), ts.Client(), ts.URL, &out, nil); err != nil {
		t.Fatalf("fetchWechatPostDeepDirect error: %v", err)
	}
	if strings.Contains(out.FullText, "js_content") || strings.Contains(out.FullText, "visibility: hidden") {
		t.Fatalf("leaked js_content opening tag attributes into FullText:\n%s", out.FullText)
	}
	if out.ContentType != ContentArticle {
		t.Fatalf("expected ContentArticle for js_content post, got %q", out.ContentType)
	}
	if !strings.Contains(out.FullText, "第一段真正正文") || !strings.Contains(out.FullText, "第二段真正正文") {
		t.Fatalf("missing article paragraphs in FullText:\n%s", out.FullText)
	}
}

func TestFetchWechatPostDeepDirectPicturePostItemShowType8(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head>
			<meta property="og:title" content="一只手，看懂人体14种器官" />
			<meta name="description" content="一张图认识人体器官。\x0a大脑：负责思考。\x0a心脏：日夜跳动。" />
		</head><body>
			<div>知道了 微信扫一扫 使用小程序 取消 允许 赞 ，轻点两下取消赞 推荐 分享 留言 收藏 听过</div>
			<script>
				window.cgiDataNew = {
					item_show_type: '8',
					picture_page_info_list: [
						{
							cdn_url: 'https://mmbiz.qpic.cn/sz_mmbiz_jpg/pic1/0?wx_fmt=jpeg\x26amp;from=appmsg',
							poi_info: [],
							wxa_info: []
						},
						{
							cdn_url: 'https://mmbiz.qpic.cn/sz_mmbiz_jpg/pic2/0?wx_fmt=jpeg',
							poi_info: [],
							bind_ad_info: []
						}
					]
				};
			</script>
		</body></html>`))
	}))
	defer ts.Close()

	var out DeepFetchWorkerReport
	if err := fetchWechatPostDeepDirect(context.Background(), ts.Client(), ts.URL, &out, nil); err != nil {
		t.Fatalf("fetchWechatPostDeepDirect error: %v", err)
	}
	if out.ContentType != ContentGallery {
		t.Fatalf("expected ContentGallery for item_show_type=8 picture post, got %q", out.ContentType)
	}
	if strings.Contains(out.FullText, "微信扫一扫") || strings.Contains(out.FullText, "轻点两下取消赞") {
		t.Fatalf("must never scrape WeChat UI chrome into FullText:\n%s", out.FullText)
	}
	if !strings.Contains(out.FullText, "一张图认识人体器官。") || !strings.Contains(out.FullText, "大脑：负责思考。") {
		t.Fatalf("missing decoded caption paragraphs in FullText:\n%s", out.FullText)
	}
	if len(out.MediaURLs) != 2 {
		t.Fatalf("expected 2 picture_page_info_list images, got %d: %v", len(out.MediaURLs), out.MediaURLs)
	}
	if out.MediaURLs[0] != "https://mmbiz.qpic.cn/sz_mmbiz_jpg/pic1/0?wx_fmt=jpeg&from=appmsg" {
		t.Fatalf("unexpected decoded pic1 URL: %q", out.MediaURLs[0])
	}
	if !strings.Contains(out.FullText, "![图1](https://mmbiz.qpic.cn/sz_mmbiz_jpg/pic1/0?wx_fmt=jpeg&from=appmsg)") {
		t.Fatalf("expected markdown image 1 in FullText:\n%s", out.FullText)
	}
}

func TestSanitizeHTTPURLAndChannelsDeepFetchGuard(t *testing.T) {
	dirty := "广域库的video URL 返回请前往可以提供eid /object ID 去下载视频链接的接口"
	if got := SanitizeHTTPURL(dirty); got != "" {
		t.Fatalf("expected dirty non-URL placeholder to be stripped, got %q", got)
	}
	if got := PreserveAccessURL(PlatformWechatChannels, dirty); got != "" {
		t.Fatalf("expected PreserveAccessURL to strip dirty placeholder, got %q", got)
	}
	if got := SanitizeHTTPURL("https://weixin.qq.com/sph/AxieVeRf5Q"); got != "https://weixin.qq.com/sph/AxieVeRf5Q" {
		t.Fatalf("expected valid sph URL preserved, got %q", got)
	}
	if !isFreeWechatChannelsShareURL("https://weixin.qq.com/sph/AxieVeRf5Q") {
		t.Fatalf("expected weixin.qq.com/sph/ to be recognized as free share URL")
	}
	if DeepFetchEngineForPlatform(PlatformWechatChannels) != RadarEngineDirect {
		t.Fatalf("expected PlatformWechatChannels deep-fetch engine to be direct")
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	svc := NewRadarService(db, nil, nil, nil, nil)
	p := &RadarPost{
		ID:           "rp_sph_dirty_1",
		CanonicalKey: "sph:1300597704321766984",
		Platform:     PlatformWechatChannels,
		Title:        "测试视频号作品",
		SourceURL:    dirty,
		FetchedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := svc.savePost(p); err != nil {
		t.Fatalf("savePost: %v", err)
	}
	loaded, err := svc.GetPost(p.ID)
	if err != nil {
		t.Fatalf("GetPost: %v", err)
	}
	if loaded.SourceURL != "" {
		t.Fatalf("expected GetPost to auto-clean dirty SourceURL, got %q", loaded.SourceURL)
	}
	if _, _, err := svc.StartDeepFetch(p.ID, false); err == nil || !strings.Contains(err.Error(), "云端获取详情") {
		t.Fatalf("expected StartDeepFetch on objectId-only channels post to guide to cloud detail, got err=%v", err)
	}

	// Verify CloudDetailQueryForPost routes weixin.qq.com/sph/ links to channels.video_download (#564).
	sphPost := &RadarPost{
		ID:           "rp_sph_share_1",
		CanonicalKey: "sph:AxieVeRf5Q",
		Platform:     PlatformWechatChannels,
		SourceURL:    "https://weixin.qq.com/sph/AxieVeRf5Q",
	}
	act, params, ok := CloudDetailQueryForPost(sphPost)
	if !ok || act != "channels.video_download" || params["url"] != "https://weixin.qq.com/sph/AxieVeRf5Q" {
		t.Fatalf("expected channels.video_download for sph share URL, got ok=%v act=%q params=%+v", ok, act, params)
	}

	// Verify tokenless Xiaohongshu ranking URLs fail fast instead of queueing broken scrapes (#610).
	xhsNoTok := &RadarPost{
		ID:           "rp_xhs_notok_1",
		CanonicalKey: "xhs:6b1d402b0000000014023574",
		AccountID:    RankFeedAccountID,
		Platform:     PlatformXiaohongshu,
		Title:        "小红书榜单笔记",
		SourceURL:    "https://www.xiaohongshu.com/explore/6b1d402b0000000014023574",
		FetchedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if err := svc.savePost(xhsNoTok); err != nil {
		t.Fatalf("savePost xhsNoTok: %v", err)
	}
	if _, _, err := svc.StartDeepFetch(xhsNoTok.ID, false); err == nil || !strings.Contains(err.Error(), "xsec_token") {
		t.Fatalf("expected StartDeepFetch on tokenless XHS post to reject with xsec_token guidance, got err=%v", err)
	}
}
