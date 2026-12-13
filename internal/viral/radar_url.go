package viral

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ParsedProfile describes a recognized benchmark creator profile (or single-post) URL.
type ParsedProfile struct {
	Platform       string
	Engine         string
	ProfileURL     string
	PlatformUserID string
	HintName       string
	NeedsResolve   bool // true for short links (v.douyin.com / xhslink.com / b23.tv) or Bilibili video URLs
	PendingAuthor  bool // true when a Douyin/XHS single-post link will be resolved to author profile in Chrome
}

var (
	rawURLInTextRe  = regexp.MustCompile(`https?://[^\s\x{3000}"'<>\]）)]+`)
	biliSpaceMidRe  = regexp.MustCompile(`^/(\d{2,16})(?:/|$)`)
	dySecUIDRe      = regexp.MustCompile(`/user/([A-Za-z0-9_-]{10,128})`)
	xhsProfileUIDRe = regexp.MustCompile(`/user/profile/([A-Za-z0-9]{16,40})`)
	ytChannelIDRe   = regexp.MustCompile(`/channel/(UC[A-Za-z0-9_-]{16,40})`)
	ytHandleRe      = regexp.MustCompile(`^/(@[A-Za-z0-9._-]{2,64})`)
	xHandleRe       = regexp.MustCompile(`^/([A-Za-z0-9_]{1,30})(?:/|$)`)
	wxNamePrefixRe  = regexp.MustCompile(`(?i)^(?:微信公众号|公众号|微信|wx|mp)\s*[:：]\s*(.+)$`)
	rssPrefixRe     = regexp.MustCompile(`(?i)^(?:rss|atom|feed)\s*[:：]\s*(https?://\S+)$`)
	wxHTMLBizRe       = regexp.MustCompile(`(?is)(?:var\s+biz\s*=\s*|__biz=)["']?([A-Za-z0-9+/=%_-]{10,48})["']?`)
	wxHTMLNickRe      = regexp.MustCompile(`(?is)(?:var\s+nickname\s*=\s*(?:htmlDecode\()?|nickname\s*:\s*)["']([^"'\n]{1,80})["']`)
	wxHTMLJsNameRe    = regexp.MustCompile(`(?is)<a[^>]*id=["']js_name["'][^>]*>(.*?)</a>`)
	wxHTMLAlbumLinkRe = regexp.MustCompile(`(?is)mp\.weixin\.qq\.com/mp/appmsgalbum\?[^"'\s<>#]+`)
	wxHTMLTagStrip    = regexp.MustCompile(`<[^>]+>`)
)

var xReservedPaths = map[string]bool{
	"home": true, "explore": true, "notifications": true, "messages": true,
	"i": true, "search": true, "settings": true, "compose": true,
	"intent": true, "login": true, "signup": true, "tos": true, "privacy": true,
}

// ExtractProfileURLs pulls one or more URLs from pasted text (supports share text blobs
// copied from Douyin/Xiaohongshu apps as well as newline-separated profile links).
func ExtractProfileURLs(raw string) []string {
	matches := rawURLInTextRe.FindAllString(strings.TrimSpace(raw), -1)
	seen := map[string]bool{}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		cleaned := strings.TrimRight(strings.TrimSpace(m), ".,;:!?，。；：！？")
		if cleaned == "" || seen[cleaned] {
			continue
		}
		seen[cleaned] = true
		out = append(out, cleaned)
	}
	return out
}

// ExtractProfileInputs extracts both profile/share URLs and line-based shorthand entries
// such as "公众号:少数派" or "rss:https://example.com/feed.xml".
func ExtractProfileInputs(raw string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}

	for _, line := range strings.Split(raw, "\n") {
		ln := strings.TrimSpace(line)
		if ln == "" {
			continue
		}
		if m := rssPrefixRe.FindStringSubmatch(ln); len(m) == 2 {
			u := strings.TrimRight(strings.TrimSpace(m[1]), ".,;:!?，。；：！？")
			if u != "" {
				seen[u] = true
				add("rss:" + u)
				continue
			}
		}
		if m := wxNamePrefixRe.FindStringSubmatch(ln); len(m) == 2 {
			name := strings.TrimSpace(m[1])
			if name != "" && !strings.HasPrefix(strings.ToLower(name), "http://") && !strings.HasPrefix(strings.ToLower(name), "https://") {
				add("公众号:" + name)
				continue
			}
		}
		for _, u := range ExtractProfileURLs(ln) {
			add(u)
		}
	}
	return out
}

func looksLikeRSSFeedURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	lowPath := strings.ToLower(strings.TrimSpace(u.Path))
	lowQuery := strings.ToLower(strings.TrimSpace(u.RawQuery))
	for _, suf := range []string{".xml", ".rss", ".atom"} {
		if strings.HasSuffix(lowPath, suf) {
			return true
		}
	}
	for _, seg := range []string{"/rss", "/feed", "/feeds/", "/atom"} {
		if strings.Contains(lowPath, seg) {
			return true
		}
	}
	if strings.Contains(lowQuery, "format=rss") || strings.Contains(lowQuery, "format=atom") || strings.Contains(lowQuery, "feed=rss") {
		return true
	}
	return false
}

// ParseProfileURL recognizes Douyin, Xiaohongshu, Bilibili, YouTube, X, WeChat Official Accounts
// (name shorthand, article links, appmsgalbum collections), WeChat Channels (preview profile & share links),
// and RSS/Atom feed URLs.
func ParseProfileURL(rawURL string) (ParsedProfile, error) {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ParsedProfile{}, fmt.Errorf("主页链接不能为空")
	}
	if m := wxNamePrefixRe.FindStringSubmatch(s); len(m) == 2 {
		name := strings.TrimSpace(m[1])
		if name != "" && !strings.HasPrefix(strings.ToLower(name), "http://") && !strings.HasPrefix(strings.ToLower(name), "https://") {
			return ParsedProfile{
				Platform:       PlatformWechatArticle,
				Engine:         RadarEngineExtension,
				ProfileURL:     "https://mp.weixin.qq.com/#handraw_wx=" + url.QueryEscape(name),
				PlatformUserID: "name:" + name,
				HintName:       name,
			}, nil
		}
	}
	if m := rssPrefixRe.FindStringSubmatch(s); len(m) == 2 {
		feedURL := strings.TrimSpace(m[1])
		fu, err := url.Parse(feedURL)
		if err != nil || fu.Host == "" {
			return ParsedProfile{}, fmt.Errorf("无法解析 RSS 链接：%s", rawURL)
		}
		return ParsedProfile{
			Platform:       PlatformRSS,
			Engine:         RadarEngineDirect,
			ProfileURL:     feedURL,
			PlatformUserID: feedURL,
			HintName:       fu.Hostname(),
		}, nil
	}
	if !strings.HasPrefix(strings.ToLower(s), "http://") && !strings.HasPrefix(strings.ToLower(s), "https://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ParsedProfile{}, fmt.Errorf("无法解析链接：%s", rawURL)
	}
	host := strings.ToLower(u.Hostname())
	path := strings.TrimSpace(u.Path)

	switch {
	case host == "space.bilibili.com":
		m := biliSpaceMidRe.FindStringSubmatch(path)
		if len(m) != 2 {
			return ParsedProfile{}, fmt.Errorf("请粘贴 B 站 UP 主主页链接（如 https://space.bilibili.com/946974）")
		}
		mid := m[1]
		return ParsedProfile{
			Platform:       PlatformBilibili,
			Engine:         RadarEngineDirect,
			ProfileURL:     "https://space.bilibili.com/" + mid,
			PlatformUserID: mid,
			HintName:       "UP主 " + mid,
		}, nil

	case host == "b23.tv" || host == "bilibili.com" || strings.HasSuffix(host, ".bilibili.com"):
		if m := biliBVIDRe.FindStringSubmatch(path); len(m) == 2 {
			return ParsedProfile{
				Platform:     PlatformBilibili,
				Engine:       RadarEngineDirect,
				ProfileURL:   "https://www.bilibili.com/video/" + m[1],
				HintName:     "B站 UP 主",
				NeedsResolve: true,
			}, nil
		}
		if host == "b23.tv" {
			return ParsedProfile{
				Platform:     PlatformBilibili,
				Engine:       RadarEngineDirect,
				ProfileURL:   s,
				NeedsResolve: true,
			}, nil
		}
		return ParsedProfile{}, fmt.Errorf("请粘贴 B 站 UP 主空间链接或视频链接")

	case host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") || host == "youtu.be":
		if m := ytChannelIDRe.FindStringSubmatch(path); len(m) == 2 {
			cid := m[1]
			return ParsedProfile{
				Platform:       PlatformYouTube,
				Engine:         RadarEngineDirect,
				ProfileURL:     "https://www.youtube.com/channel/" + cid,
				PlatformUserID: cid,
				HintName:       cid,
			}, nil
		}
		if m := ytHandleRe.FindStringSubmatch(path); len(m) == 2 {
			handle := m[1]
			return ParsedProfile{
				Platform:   PlatformYouTube,
				Engine:     RadarEngineDirect,
				ProfileURL: "https://www.youtube.com/" + handle,
				HintName:   handle,
			}, nil
		}
		if strings.HasPrefix(path, "/c/") || strings.HasPrefix(path, "/user/") {
			parts := strings.Split(strings.Trim(path, "/"), "/")
			if len(parts) >= 2 && parts[1] != "" {
				return ParsedProfile{
					Platform:   PlatformYouTube,
					Engine:     RadarEngineDirect,
					ProfileURL: "https://www.youtube.com/" + parts[0] + "/" + parts[1],
					HintName:   parts[1],
				}, nil
			}
		}
		// Single YouTube video / short link -> FetchYouTubeDirect automatically extracts channelId from HTML.
		if host == "youtu.be" || strings.TrimSpace(u.Query().Get("v")) != "" || ytShortIDRe.MatchString(path) {
			return ParsedProfile{
				Platform:   PlatformYouTube,
				Engine:     RadarEngineDirect,
				ProfileURL: s,
				HintName:   "YouTube 频道",
			}, nil
		}
		return ParsedProfile{}, fmt.Errorf("请粘贴 YouTube 频道主页或视频链接（如 https://www.youtube.com/@handle）")

	case host == "douyin.com" || strings.HasSuffix(host, ".douyin.com") || host == "iesdouyin.com" || strings.HasSuffix(host, ".iesdouyin.com"):
		if host == "v.douyin.com" {
			return ParsedProfile{
				Platform:     PlatformDouyin,
				Engine:       RadarEngineExtension,
				ProfileURL:   s,
				NeedsResolve: true,
			}, nil
		}
		if m := dySecUIDRe.FindStringSubmatch(path); len(m) == 2 {
			secUID := m[1]
			return ParsedProfile{
				Platform:       PlatformDouyin,
				Engine:         RadarEngineExtension,
				ProfileURL:     "https://www.douyin.com/user/" + secUID,
				PlatformUserID: secUID,
				HintName:       "抖音号 " + shortTail(secUID, 8),
			}, nil
		}
		if secUID := strings.TrimSpace(u.Query().Get("sec_uid")); secUID != "" {
			return ParsedProfile{
				Platform:       PlatformDouyin,
				Engine:         RadarEngineExtension,
				ProfileURL:     "https://www.douyin.com/user/" + secUID,
				PlatformUserID: secUID,
				HintName:       "抖音号 " + shortTail(secUID, 8),
			}, nil
		}
		// Support single Douyin video/note share links (e.g. iesdouyin.com/share/video/<id> or douyin.com/video/<id>).
		// Chrome extension worker will open the video page, locate the author's /user/<sec_uid> profile, and upgrade this account.
		if m := dyVideoIDRe.FindStringSubmatch(path); len(m) == 2 {
			vid := m[1]
			kind := "video"
			if strings.Contains(path, "/note/") {
				kind = "note"
			}
			return ParsedProfile{
				Platform:      PlatformDouyin,
				Engine:        RadarEngineExtension,
				ProfileURL:    "https://www.douyin.com/" + kind + "/" + vid,
				HintName:      "抖音作者（解析中…" + shortTail(vid, 5) + "）",
				PendingAuthor: true,
			}, nil
		}
		if modalID := strings.TrimSpace(u.Query().Get("modal_id")); modalID != "" {
			return ParsedProfile{
				Platform:      PlatformDouyin,
				Engine:        RadarEngineExtension,
				ProfileURL:    "https://www.douyin.com/video/" + modalID,
				HintName:      "抖音作者（解析中…" + shortTail(modalID, 5) + "）",
				PendingAuthor: true,
			}, nil
		}
		return ParsedProfile{}, fmt.Errorf("请粘贴抖音博主主页链接或作品分享链接（如 v.douyin.com/... 或 douyin.com/user/...）")

	case host == "xiaohongshu.com" || strings.HasSuffix(host, ".xiaohongshu.com") || host == "xhslink.com":
		if host == "xhslink.com" {
			return ParsedProfile{
				Platform:     PlatformXiaohongshu,
				Engine:       RadarEngineExtension,
				ProfileURL:   s,
				NeedsResolve: true,
			}, nil
		}
		if m := xhsProfileUIDRe.FindStringSubmatch(path); len(m) == 2 {
			uid := m[1]
			return ParsedProfile{
				Platform:       PlatformXiaohongshu,
				Engine:         RadarEngineExtension,
				ProfileURL:     "https://www.xiaohongshu.com/user/profile/" + uid,
				PlatformUserID: uid,
				HintName:       "小红书号 " + shortTail(uid, 8),
			}, nil
		}
		if m := xhsNoteIDRe.FindStringSubmatch(path); len(m) == 2 {
			nid := m[1]
			return ParsedProfile{
				Platform:      PlatformXiaohongshu,
				Engine:        RadarEngineExtension,
				ProfileURL:    s,
				HintName:      "小红书作者（解析中…" + shortTail(nid, 5) + "）",
				PendingAuthor: true,
			}, nil
		}
		return ParsedProfile{}, fmt.Errorf("请粘贴小红书博主主页链接或笔记分享链接（如 xiaohongshu.com/user/profile/... 或 xhslink.com/...）")

	case host == "x.com" || strings.HasSuffix(host, ".x.com") || host == "twitter.com" || strings.HasSuffix(host, ".twitter.com"):
		m := xHandleRe.FindStringSubmatch(path)
		if len(m) != 2 {
			return ParsedProfile{}, fmt.Errorf("请粘贴 X (Twitter) 博主主页或推文链接（如 https://x.com/karpathy）")
		}
		handle := strings.TrimSpace(m[1])
		low := strings.ToLower(handle)
		if xReservedPaths[low] {
			return ParsedProfile{}, fmt.Errorf("请粘贴具体 X 博主主页链接（如 https://x.com/karpathy），而非系统页面")
		}
		return ParsedProfile{
			Platform:       PlatformXArticle,
			Engine:         RadarEngineExtension,
			ProfileURL:     "https://x.com/" + handle,
			PlatformUserID: low,
			HintName:       "@" + handle,
		}, nil

	case host == "mp.weixin.qq.com":
		lowPath := strings.ToLower(path)
		q := u.Query()
		if strings.HasPrefix(lowPath, "/mp/appmsgalbum") {
			biz := strings.TrimSpace(q.Get("__biz"))
			albumID := strings.TrimSpace(q.Get("album_id"))
			if biz == "" || albumID == "" {
				return ParsedProfile{}, fmt.Errorf("公众号合集链接缺少 __biz 或 album_id 参数")
			}
			canon := fmt.Sprintf("https://mp.weixin.qq.com/mp/appmsgalbum?__biz=%s&action=getalbum&album_id=%s", url.QueryEscape(biz), url.QueryEscape(albumID))
			return ParsedProfile{
				Platform:       PlatformWechatArticle,
				Engine:         RadarEngineDirect,
				ProfileURL:     canon,
				PlatformUserID: "album:" + biz + ":" + albumID,
				HintName:       "公众号合集 " + shortTail(albumID, 6),
			}, nil
		}
		if strings.HasPrefix(lowPath, "/mp/profile_ext") {
			biz := strings.TrimSpace(q.Get("__biz"))
			if biz == "" {
				return ParsedProfile{}, fmt.Errorf("公众号主页链接缺少 __biz 参数")
			}
			return ParsedProfile{
				Platform:       PlatformWechatArticle,
				Engine:         RadarEngineExtension,
				ProfileURL:     "https://mp.weixin.qq.com/mp/profile_ext?action=home&__biz=" + url.QueryEscape(biz),
				PlatformUserID: biz,
				HintName:       "公众号 " + shortTail(biz, 8),
			}, nil
		}
		if strings.HasPrefix(lowPath, "/s") || strings.HasPrefix(lowPath, "/mp/appmsg/show") {
			biz := strings.TrimSpace(q.Get("__biz"))
			return ParsedProfile{
				Platform:       PlatformWechatArticle,
				Engine:         RadarEngineExtension,
				ProfileURL:     CanonicalizeURL(s),
				PlatformUserID: biz,
				HintName:       "公众号（解析中…）",
				NeedsResolve:   true,
				PendingAuthor:  biz == "",
			}, nil
		}
		return ParsedProfile{}, fmt.Errorf("请粘贴公众号文章链接、合集链接，或直接输入「公众号:名称」")

	case host == "weixin.qq.com" && strings.HasPrefix(strings.ToLower(path), "/sph/"):
		m := wxSphShortRe.FindStringSubmatch(path)
		if len(m) != 2 {
			return ParsedProfile{}, fmt.Errorf("视频号分享链接格式无效（示例：https://weixin.qq.com/sph/xxxxx）")
		}
		code := m[1]
		return ParsedProfile{
			Platform:       PlatformWechatChannels,
			Engine:         RadarEngineDirect,
			ProfileURL:     "https://weixin.qq.com/sph/" + code,
			PlatformUserID: "sph:" + code,
			HintName:       "视频号（解析中…" + shortTail(code, 5) + "）",
			NeedsResolve:   true,
		}, nil

	case host == "channels.weixin.qq.com":
		lowPath := strings.ToLower(path)
		q := u.Query()
		if strings.Contains(lowPath, "/pages/profile") {
			eid := strings.TrimSpace(q.Get("eid"))
			if eid == "" {
				return ParsedProfile{}, fmt.Errorf("视频号主页预览链接缺少 eid 参数")
			}
			return ParsedProfile{
				Platform:       PlatformWechatChannels,
				Engine:         RadarEngineDirect,
				ProfileURL:     "https://channels.weixin.qq.com/finder-preview/pages/profile?eid=" + url.QueryEscape(eid),
				PlatformUserID: "eid:" + eid,
				HintName:       "视频号 " + shortTail(eid, 8),
			}, nil
		}
		if strings.Contains(lowPath, "/pages/sph") {
			id := strings.TrimSpace(q.Get("id"))
			if id != "" {
				return ParsedProfile{
					Platform:       PlatformWechatChannels,
					Engine:         RadarEngineDirect,
					ProfileURL:     "https://weixin.qq.com/sph/" + id,
					PlatformUserID: "sph:" + id,
					HintName:       "视频号（解析中…" + shortTail(id, 5) + "）",
				}, nil
			}
		}
		if eid := strings.TrimSpace(q.Get("eid")); eid != "" {
			return ParsedProfile{
				Platform:       PlatformWechatChannels,
				Engine:         RadarEngineDirect,
				ProfileURL:     "https://channels.weixin.qq.com/finder-preview/pages/feed?eid=" + url.QueryEscape(eid),
				PlatformUserID: "feed:" + eid,
				HintName:       "视频号（解析中…" + shortTail(eid, 5) + "）",
			}, nil
		}
		return ParsedProfile{}, fmt.Errorf("请粘贴视频号主页预览链接或 weixin.qq.com/sph/... 分享链接")

	case looksLikeRSSFeedURL(u):
		return ParsedProfile{
			Platform:       PlatformRSS,
			Engine:         RadarEngineDirect,
			ProfileURL:     s,
			PlatformUserID: s,
			HintName:       host,
		}, nil
	}

	return ParsedProfile{}, fmt.Errorf("暂不支持该链接平台（支持：抖音、小红书、B站、YouTube、X、公众号:名称 / 公众号文章或合集、视频号链接、RSS 订阅源）")
}

// ResolveShortProfileURL follows redirects for short share links (v.douyin.com / xhslink.com / b23.tv)
// and resolves Bilibili single-video links into the UP master's space profile.
func ResolveShortProfileURL(ctx context.Context, hc *http.Client, p ParsedProfile) (ParsedProfile, error) {
	if !p.NeedsResolve || hc == nil {
		return p, nil
	}

	// Fast path: Bilibili video URL -> query keyless view API to get UP master's mid directly.
	if p.Platform == PlatformBilibili {
		if m := biliBVIDRe.FindStringSubmatch(p.ProfileURL); len(m) == 2 {
			if resolved, ok := resolveBiliVideoAuthor(ctx, hc, m[1]); ok {
				return resolved, nil
			}
		}
	}

	// Fast path: WeChat Official Account article URL -> extract __biz and nickname directly from HTML.
	if p.Platform == PlatformWechatArticle {
		if resolved, ok := resolveWechatArticleAuthor(ctx, hc, p); ok {
			return resolved, nil
		}
		// Graceful fallback: let Chrome extension resolve or query if direct HTML fetch was rate-limited.
		p.NeedsResolve = false
		return p, nil
	}

	// Fast path: WeChat Channels short share link (weixin.qq.com/sph/<id>) -> inspect 1st redirect hop
	// to distinguish creator profile links (/pages/profile?eid=...) from single video share links (/pages/sph?id=...).
	if p.Platform == PlatformWechatChannels {
		noFollow := *hc
		noFollow.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
		if req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.ProfileURL, nil); err == nil {
			req.Header.Set("User-Agent", radarBrowserUA)
			if resp, err := noFollow.Do(req); err == nil {
				loc := strings.TrimSpace(resp.Header.Get("Location"))
				resp.Body.Close()
				if loc != "" {
					if baseU, bErr := url.Parse(p.ProfileURL); bErr == nil {
						if locU, lErr := url.Parse(loc); lErr == nil {
							target := baseU.ResolveReference(locU).String()
							if parsed, pErr := ParseProfileURL(target); pErr == nil && parsed.Platform == PlatformWechatChannels {
								parsed.NeedsResolve = false
								return parsed, nil
							}
						}
					}
				}
			}
		}
		p.NeedsResolve = false
		return p, nil
	}

	// Follow only the first redirect hop cleanly (avoid downloading heavy SSR pages or redirect loops).
	noFollow := *hc
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.ProfileURL, nil)
	if err != nil {
		return p, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1")
	resp, err := noFollow.Do(req)
	if err != nil {
		return p, fmt.Errorf("短链解析失败：%w", err)
	}
	defer resp.Body.Close()

	target := strings.TrimSpace(resp.Header.Get("Location"))
	if target == "" {
		target = resp.Request.URL.String()
	} else if baseU, bErr := url.Parse(p.ProfileURL); bErr == nil {
		if locU, lErr := url.Parse(target); lErr == nil {
			target = baseU.ResolveReference(locU).String()
		}
	}
	if target == "" || target == p.ProfileURL {
		return p, fmt.Errorf("短链未跳转到有效页面")
	}
	parsed, err := ParseProfileURL(target)
	if err != nil {
		return p, err
	}
	// If a b23.tv short link redirected to a Bilibili BV video, resolve its UP master mid now.
	if parsed.Platform == PlatformBilibili && parsed.NeedsResolve {
		if m := biliBVIDRe.FindStringSubmatch(parsed.ProfileURL); len(m) == 2 {
			if resolved, ok := resolveBiliVideoAuthor(ctx, hc, m[1]); ok {
				return resolved, nil
			}
		}
	}
	return parsed, nil
}

func resolveBiliVideoAuthor(ctx context.Context, hc *http.Client, bvid string) (ParsedProfile, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bilibili.com/x/web-interface/view?bvid="+bvid, nil)
	if err != nil {
		return ParsedProfile{}, false
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	req.Header.Set("Referer", "https://www.bilibili.com/")
	resp, err := hc.Do(req)
	if err != nil {
		return ParsedProfile{}, false
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ParsedProfile{}, false
	}
	var body struct {
		Code int `json:"code"`
		Data struct {
			Owner struct {
				Mid  int64  `json:"mid"`
				Name string `json:"name"`
			} `json:"owner"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Code != 0 || body.Data.Owner.Mid <= 0 {
		return ParsedProfile{}, false
	}
	mid := strconv.FormatInt(body.Data.Owner.Mid, 10)
	return ParsedProfile{
		Platform:       PlatformBilibili,
		Engine:         RadarEngineDirect,
		ProfileURL:     "https://space.bilibili.com/" + mid,
		PlatformUserID: mid,
		HintName:       firstNonEmptyStr(body.Data.Owner.Name, "UP主 "+mid),
	}, true
}

func resolveWechatArticleAuthor(ctx context.Context, hc *http.Client, orig ParsedProfile) (ParsedProfile, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, orig.ProfileURL, nil)
	if err != nil {
		return ParsedProfile{}, false
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	req.Header.Set("Referer", "https://mp.weixin.qq.com/")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := hc.Do(req)
	if err != nil {
		return ParsedProfile{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ParsedProfile{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return ParsedProfile{}, false
	}
	doc := string(raw)
	biz := strings.TrimSpace(orig.PlatformUserID)
	if biz == "" {
		if m := wxHTMLBizRe.FindStringSubmatch(doc); len(m) == 2 {
			cand := strings.TrimSpace(m[1])
			if dec, dErr := url.QueryUnescape(cand); dErr == nil && dec != "" {
				cand = dec
			}
			if len(cand) >= 10 {
				biz = cand
			}
		}
	}
	nick := ""
	if m := wxHTMLJsNameRe.FindStringSubmatch(doc); len(m) == 2 {
		nick = strings.TrimSpace(html.UnescapeString(wxHTMLTagStrip.ReplaceAllString(m[1], "")))
	}
	if nick == "" {
		if m := wxHTMLNickRe.FindStringSubmatch(doc); len(m) == 2 {
			nick = strings.TrimSpace(html.UnescapeString(m[1]))
		}
	}
	albumBiz, albumIDs := extractWechatAlbumsFromHTML(doc, biz)
	if biz == "" && albumBiz != "" {
		biz = albumBiz
	}
	if biz == "" && nick == "" {
		return ParsedProfile{}, false
	}
	out := orig
	out.NeedsResolve = false
	out.PendingAuthor = false
	if biz != "" && len(albumIDs) > 0 {
		out.Engine = RadarEngineDirect
		out.PlatformUserID = "album:" + biz + ":" + strings.Join(albumIDs, ",")
		out.ProfileURL = fmt.Sprintf(
			"https://mp.weixin.qq.com/mp/appmsgalbum?__biz=%s&action=getalbum&album_id=%s",
			url.QueryEscape(biz),
			url.QueryEscape(albumIDs[0]),
		)
		out.HintName = firstNonEmptyStr(nick, "公众号合集 "+shortTail(albumIDs[0], 6))
		return out, true
	}
	if biz != "" {
		out.PlatformUserID = biz
		out.ProfileURL = "https://mp.weixin.qq.com/mp/profile_ext?action=home&__biz=" + url.QueryEscape(biz)
	} else {
		out.PlatformUserID = "name:" + nick
		out.ProfileURL = "https://mp.weixin.qq.com/#handraw_wx=" + url.QueryEscape(nick)
	}
	out.HintName = firstNonEmptyStr(nick, "公众号 "+shortTail(biz, 8))
	return out, true
}

// extractWechatAlbumsFromHTML extracts public WeChat Official Account collection IDs
// embedded in an article HTML page, restricting results to albums owned by the same __biz.
func extractWechatAlbumsFromHTML(doc, wantBiz string) (resolvedBiz string, albumIDs []string) {
	wantBiz = strings.TrimSpace(wantBiz)
	resolvedBiz = wantBiz
	seen := map[string]bool{}
	for _, rawLink := range wxHTMLAlbumLinkRe.FindAllString(doc, -1) {
		norm := strings.ReplaceAll(rawLink, `\x26amp;`, "&")
		norm = strings.ReplaceAll(norm, `\x26`, "&")
		norm = strings.ReplaceAll(norm, `\u0026`, "&")
		norm = html.UnescapeString(norm)
		u, err := url.Parse("https://" + norm)
		if err != nil {
			continue
		}
		q := u.Query()
		b := strings.TrimSpace(q.Get("__biz"))
		aid := strings.TrimSpace(q.Get("album_id"))
		if b == "" || len(aid) < 8 {
			continue
		}
		validDigits := true
		for i := 0; i < len(aid); i++ {
			if aid[i] < '0' || aid[i] > '9' {
				validDigits = false
				break
			}
		}
		if !validDigits {
			continue
		}
		if resolvedBiz == "" {
			resolvedBiz = b
		}
		if b != resolvedBiz || seen[aid] {
			continue
		}
		seen[aid] = true
		albumIDs = append(albumIDs, aid)
		if len(albumIDs) >= 4 {
			break
		}
	}
	return resolvedBiz, albumIDs
}

func shortTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
