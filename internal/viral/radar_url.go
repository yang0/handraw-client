package viral

import (
	"context"
	"encoding/json"
	"fmt"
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

// ParseProfileURL recognizes Douyin, Xiaohongshu, Bilibili, and YouTube creator profile URLs
// as well as single video/note share links (which automatically resolve to the creator's profile).
func ParseProfileURL(rawURL string) (ParsedProfile, error) {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ParsedProfile{}, fmt.Errorf("主页链接不能为空")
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
	}

	return ParsedProfile{}, fmt.Errorf("暂不支持该链接平台（当前支持：抖音、小红书、B站、YouTube、X 主页或作品链接）")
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

func shortTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
