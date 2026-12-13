package viral

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCanonicalKeyAndHumanCount(t *testing.T) {
	cases := []struct {
		platform string
		url      string
		want     string
	}{
		{PlatformXiaohongshu, "https://www.xiaohongshu.com/explore/66ab1234567890abcdef1234?xsec_token=abc&spm=1", "xhs:66ab1234567890abcdef1234"},
		{PlatformYouTube, "https://www.youtube.com/watch?v=dQw4w9WgXcQ&si=tracking123", "yt:dQw4w9WgXcQ"},
		{PlatformYouTube, "https://youtu.be/dQw4w9WgXcQ?t=42", "yt:dQw4w9WgXcQ"},
		{PlatformXArticle, "https://x.com/alice/status/1892345678901234567?s=20&t=xyz", "x:1892345678901234567"},
		{PlatformDouyin, "https://www.douyin.com/video/7391234567890123456?from=share", "dy:7391234567890123456"},
		{PlatformWechatArticle, "https://mp.weixin.qq.com/s/AbCdEfGhIjKlMnOpQrStUv?chksm=123&scene=21", "wx:AbCdEfGhIjKlMnOpQrStUv"},
	}
	for _, tc := range cases {
		got := CanonicalKeyFor(tc.platform, tc.url, "")
		if got != tc.want {
			t.Fatalf("CanonicalKeyFor(%q, %q) = %q, want %q", tc.platform, tc.url, got, tc.want)
		}
	}

	counts := map[string]int64{
		"1234":    1234,
		"1,234":   1234,
		"1.2万":   12000,
		"10万+":  100000,
		"3.5w":    35000,
		"2.4K":    2400,
		"1.5M":    1500000,
		"invalid": 0,
	}
	for raw, want := range counts {
		if got := ParseHumanCount(raw); got != want {
			t.Fatalf("ParseHumanCount(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestRSSDriverRSSAtomAndJSONFeed(t *testing.T) {
	rssXML := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/">
  <channel>
    <title>Demo Feed</title>
    <item>
      <title>AI Agent 爆款写法</title>
      <link>https://example.com/post-1?utm_source=rss</link>
      <description><![CDATA[<p>核心摘要</p><img src="https://example.com/cover.jpg" />]]></description>
      <pubDate>Mon, 02 Jan 2026 15:04:05 +0000</pubDate>
      <category>AI</category>
    </item>
  </channel>
</rss>`
	items, err := ParseFeedBytes([]byte(rssXML), RSSFeedEntry{Name: "Demo", Category: "AI工具"})
	if err != nil || len(items) != 1 {
		t.Fatalf("RSS parse failed: len=%d err=%v", len(items), err)
	}
	if items[0].Title != "AI Agent 爆款写法" || items[0].CoverURL != "https://example.com/cover.jpg" || items[0].Category != "AI工具" {
		t.Fatalf("unexpected RSS item: %+v", items[0])
	}

	atomXML := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Atom Blog</title>
  <entry>
    <id>tag:example.com,2026:1</id>
    <title>Atom Entry</title>
    <link href="https://example.com/atom-1" rel="alternate"/>
    <summary>Hello Atom</summary>
    <published>2026-01-05T10:00:00Z</published>
    <author><name>Alice</name></author>
  </entry>
</feed>`
	aItems, err := ParseFeedBytes([]byte(atomXML), RSSFeedEntry{})
	if err != nil || len(aItems) != 1 || aItems[0].AuthorName != "Alice" {
		t.Fatalf("Atom parse failed: items=%+v err=%v", aItems, err)
	}

	jf := `{"version":"https://jsonfeed.org/version/1.1","title":"JF","items":[{"id":"1","url":"https://example.com/jf1","title":"JSON Feed Post","summary":"Quick brief","image":"https://example.com/img.png"}]}`
	jItems, err := ParseFeedBytes([]byte(jf), RSSFeedEntry{})
	if err != nil || len(jItems) != 1 || jItems[0].CoverURL != "https://example.com/img.png" {
		t.Fatalf("JSON feed parse failed: items=%+v err=%v", jItems, err)
	}
}

func TestHTTPJSONDriverDeclarativeMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "ai" {
			t.Errorf("expected query param q=ai, got %q", r.URL.Query().Get("q"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": {
				"brief": "## 今日摘要",
				"list": [
					{
						"id": "101",
						"word": "爆款选题方法论",
						"author": {"name": "博主A"},
						"hot_value": "12.5万",
						"cover": ["https://img.example.com/1.jpg"]
					}
				]
			}
		}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	reg := NewRegistry()
	m := &SourceManifest{
		ID:      "test-hot",
		Name:    "测试热榜",
		Driver:  DriverHTTPJSON,
		Mode:    ModeSearch,
		Enabled: true,
		Config: json.RawMessage(`{
			"url": "` + srv.URL + `?q={{input.query}}",
			"itemsPath": "data.list",
			"briefPath": "data.brief",
			"defaults": {"platform": "douyin", "contentType": "topic", "category": "运营"},
			"mapping": {
				"id": "id",
				"title": "【热榜】{{word}}",
				"sourceUrl": "https://www.douyin.com/search/{{url:word}}",
				"authorName": "author.name",
				"coverUrl": "cover.0",
				"metrics.heat": "hot_value"
			}
		}`),
	}
	if err := reg.Save(dir, m); err != nil {
		t.Fatal(err)
	}
	res, err := reg.Run(context.Background(), dir, "test-hot", RunOptions{
		Inputs: map[string]any{"query": "ai"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Brief != "## 今日摘要" || len(res.Items) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	it := res.Items[0]
	if it.Title != "【热榜】爆款选题方法论" || it.Metrics.Heat != 125000 || it.AuthorName != "博主A" || it.CoverURL != "https://img.example.com/1.jpg" {
		t.Fatalf("unexpected mapped item: %+v", it)
	}
}

func TestPackAndPushDrivers(t *testing.T) {
	dir := t.TempDir()
	reg := NewRegistry()

	// Pack driver
	packManifest := &SourceManifest{
		ID:      "my-pack",
		Name:    "爆款包",
		Driver:  DriverPack,
		Mode:    ModeCatalog,
		Enabled: true,
		Config:  json.RawMessage(`{"dataFile":"items.json","defaults":{"platform":"wechat_article"}}`),
	}
	if err := reg.Save(dir, packManifest); err != nil {
		t.Fatal(err)
	}
	packJSON := `[{"title":"10万+复盘","summary":"结构拆解","metrics":{"likes":3200},"tags":["运营"]}]`
	if err := os.WriteFile(filepath.Join(dir, "my-pack", "items.json"), []byte(packJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := reg.Run(context.Background(), dir, "my-pack", RunOptions{Query: "复盘"})
	if err != nil || len(res.Items) != 1 || res.Items[0].Metrics.Likes != 3200 {
		t.Fatalf("pack driver failed: res=%+v err=%v", res, err)
	}

	// Push driver
	pushManifest := &SourceManifest{
		ID:      "my-push",
		Name:    "外部推送",
		Driver:  DriverPush,
		Mode:    ModePush,
		Enabled: true,
	}
	if err := reg.Save(dir, pushManifest); err != nil {
		t.Fatal(err)
	}
	added, err := reg.AppendPushItems(dir, "my-push", []FeedItem{
		{Title: "视频号爆款", Platform: PlatformWechatChannels, Metrics: Metrics{Likes: 5000}},
	})
	if err != nil || added != 1 {
		t.Fatalf("AppendPushItems failed: added=%d err=%v", added, err)
	}
	pRes, err := reg.Run(context.Background(), dir, "my-push", RunOptions{})
	if err != nil || len(pRes.Items) != 1 || pRes.Items[0].Platform != PlatformWechatChannels {
		t.Fatalf("push driver run failed: %+v err=%v", pRes, err)
	}
}

func TestCommandDriverTrustGateAndExecution(t *testing.T) {
	dir := t.TempDir()
	reg := NewRegistry()

	var cmdArr []string
	if runtime.GOOS == "windows" {
		cmdArr = []string{"powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "adapter.ps1", "{{input.query}}"}
	} else {
		cmdArr = []string{"sh", "adapter.sh", "{{input.query}}"}
	}
	cfgBytes, _ := json.Marshal(CommandConfig{Command: cmdArr})
	m := &SourceManifest{
		ID:      "cmd-demo",
		Name:    "本地深挖",
		Driver:  DriverCommand,
		Mode:    ModeSearch,
		Enabled: true,
		Config:  cfgBytes,
	}
	if err := reg.Save(dir, m); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		ps := "param([string]$q)\n[Console]::Error.WriteLine('{\"type\":\"progress\",\"percent\":50,\"message\":\"halfway\"}')\n$obj = @{ schema = 'handraw.viral.feed.v1'; brief = ('# Brief for ' + $q); items = @(@{ title = ('Hit ' + $q); platform = 'youtube'; metrics = @{ views = 90000 } }) }\n$obj | ConvertTo-Json -Depth 5 -Compress\n"
		if err := os.WriteFile(filepath.Join(dir, "cmd-demo", "adapter.ps1"), []byte(ps), 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		sh := "#!/bin/sh\necho '{\"type\":\"progress\",\"percent\":50,\"message\":\"halfway\"}' >&2\nprintf '{\"schema\":\"handraw.viral.feed.v1\",\"brief\":\"# Brief for %s\",\"items\":[{\"title\":\"Hit %s\",\"platform\":\"youtube\",\"metrics\":{\"views\":90000}}]}' \"$1\" \"$1\"\n"
		if err := os.WriteFile(filepath.Join(dir, "cmd-demo", "adapter.sh"), []byte(sh), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// Must reject execution before explicit user trust approval.
	if _, err := reg.Run(context.Background(), dir, "cmd-demo", RunOptions{Inputs: map[string]any{"query": "AI"}}); err == nil {
		t.Fatal("expected untrusted command driver to be rejected")
	}

	// Approve trust and run.
	if _, err := reg.ApproveCommand(dir, "cmd-demo"); err != nil {
		t.Fatal(err)
	}
	var gotProgress []ProgressEvent
	res, err := reg.Run(context.Background(), dir, "cmd-demo", RunOptions{
		Inputs: map[string]any{"query": "Agent"},
		OnProgress: func(ev ProgressEvent) {
			gotProgress = append(gotProgress, ev)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Brief, "Brief for Agent") || len(res.Items) != 1 || res.Items[0].Metrics.Views != 90000 {
		t.Fatalf("unexpected command result: %+v", res)
	}
	if len(gotProgress) == 0 || gotProgress[0].Percent != 50 {
		t.Fatalf("expected stderr progress event, got %+v", gotProgress)
	}
}

func TestDefaultPresetsSeedingAndOfflineInstall(t *testing.T) {
	dir := t.TempDir()
	reg := NewRegistry()
	reg.EnsureDefaultSources(dir)
	list := reg.List(dir, nil)
	if len(list) != 5 {
		t.Fatalf("expected 5 default starter sources seeded, got %d", len(list))
	}
	// Deleting one starter must NOT be re-seeded on subsequent EnsureDefaultSources calls.
	if err := reg.Delete(dir, "zhihu-hot"); err != nil {
		t.Fatal(err)
	}
	reg.EnsureDefaultSources(dir)
	if len(reg.List(dir, nil)) != 4 {
		t.Fatalf("deleted starter should not be re-seeded")
	}
	// Offline install of a verified real preset should work immediately.
	m, ok, err := reg.InstallBuiltinPreset(dir, "weibo-hot")
	if err != nil || !ok || m.ID != "weibo-hot" {
		t.Fatalf("InstallBuiltinPreset failed: ok=%v err=%v", ok, err)
	}
	if m2, ok2, err2 := reg.InstallBuiltinPreset(dir, "hellogithub-hot"); err2 != nil || !ok2 || m2.ID != "hellogithub-hot" {
		t.Fatalf("InstallBuiltinPreset(hellogithub-hot) failed: ok=%v err=%v", ok2, err2)
	}
	if len(BuiltinOfficialCatalog()) != 21 {
		t.Fatalf("expected 21 real official sources in catalog, got %d", len(BuiltinOfficialCatalog()))
	}
}
