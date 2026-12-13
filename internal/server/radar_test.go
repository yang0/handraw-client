package server

import (
	"strings"
	"testing"
)

func TestParseRSS20AndAtom(t *testing.T) {
	rssXML := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
  <title>测试专栏</title>
  <item>
    <title>第一篇热点文章</title>
    <link>https://example.com/1</link>
    <description><![CDATA[<p>包含 <b>HTML</b> 的摘要内容</p>]]></description>
    <pubDate>Fri, 12 Dec 2026 08:00:00 GMT</pubDate>
  </item>
</channel></rss>`

	feedTitle, items, err := parseRSSOrAtom("rss_1", "", []byte(rssXML))
	if err != nil {
		t.Fatalf("parseRSSOrAtom rss failed: %v", err)
	}
	if feedTitle != "测试专栏" || len(items) != 1 {
		t.Fatalf("unexpected rss parse: title=%q len=%d", feedTitle, len(items))
	}
	if strings.Contains(items[0].Summary, "<p>") || !strings.Contains(items[0].Summary, "HTML") {
		t.Fatalf("expected cleaned summary, got %q", items[0].Summary)
	}

	atomXML := `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Atom 科技观察</title>
  <entry>
    <title>Atom 新文章</title>
    <link rel="alternate" href="https://example.com/atom/1"/>
    <summary>简洁摘要</summary>
    <updated>2026-12-12T10:00:00Z</updated>
  </entry>
</feed>`

	aTitle, aItems, err := parseRSSOrAtom("rss_2", "", []byte(atomXML))
	if err != nil {
		t.Fatalf("parseRSSOrAtom atom failed: %v", err)
	}
	if aTitle != "Atom 科技观察" || len(aItems) != 1 || aItems[0].URL != "https://example.com/atom/1" {
		t.Fatalf("unexpected atom parse: title=%q items=%+v", aTitle, aItems)
	}
}
