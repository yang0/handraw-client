package viral

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// ParsedProfile describes a recognized benchmark creator profile URL.
type ParsedProfile struct {
	Platform       string
	Engine         string
	ProfileURL     string
	PlatformUserID string
	HintName       string
	NeedsResolve   bool // true for short links (v.douyin.com / xhslink.com / b23.tv)
}

var (
	rawURLInTextRe  = regexp.MustCompile(`https?://[^\s\x{3000}"'<>\]）)]+`)
	biliSpaceMidRe  = regexp.MustCompile(`^/(\d{2,16})(?:/|$)`)
	dySecUIDRe      = regexp.MustCompile(`/user/([A-Za-z0-9_-]{10,128})`)
	xhsProfileUIDRe = regexp.MustCompile(`/user/profile/([A-Za-z0-9]{16,40})`)
	ytChannelIDRe   = regexp.MustCompile(`/channel/(UC[A-Za-z0-9_-]{16,40})`)
	ytHandleRe      = regexp.MustCompile(`^/(@[A-Za-z0-9._-]{2,64})`)
)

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

// ParseProfileURL recognizes a Douyin, Xiaohongshu, Bilibili, or YouTube creator profile URL.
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

	case host == "b23.tv":
		return ParsedProfile{
			Platform:     PlatformBilibili,
			Engine:       RadarEngineDirect,
			ProfileURL:   s,
			NeedsResolve: true,
		}, nil

	case host == "youtube.com" || strings.HasSuffix(host, ".youtube.com"):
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
		return ParsedProfile{}, fmt.Errorf("请粘贴 YouTube 频道主页（如 https://www.youtube.com/@handle 或 /channel/UC...）")

	case host == "douyin.com" || strings.HasSuffix(host, ".douyin.com") || host == "iesdouyin.com":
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
		return ParsedProfile{}, fmt.Errorf("请粘贴抖音博主主页链接（如 https://www.douyin.com/user/MS4wLjAB... 或 v.douyin.com 分享短链）")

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
		return ParsedProfile{}, fmt.Errorf("请粘贴小红书博主主页链接（如 https://www.xiaohongshu.com/user/profile/... 或 xhslink.com 短链）")
	}

	return ParsedProfile{}, fmt.Errorf("暂不支持该链接平台（当前支持：抖音、小红书、B站、YouTube 主页）")
}

// ResolveShortProfileURL follows redirects for short share links (v.douyin.com / xhslink.com / b23.tv)
// and re-parses the canonical profile URL.
func ResolveShortProfileURL(ctx context.Context, hc *http.Client, p ParsedProfile) (ParsedProfile, error) {
	if !p.NeedsResolve || hc == nil {
		return p, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.ProfileURL, nil)
	if err != nil {
		return p, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	resp, err := hc.Do(req)
	if err != nil {
		return p, fmt.Errorf("短链解析失败：%w", err)
	}
	defer resp.Body.Close()
	finalURL := resp.Request.URL.String()
	if finalURL == "" || finalURL == p.ProfileURL {
		return p, fmt.Errorf("短链未跳转到有效博主主页")
	}
	parsed, err := ParseProfileURL(finalURL)
	if err != nil {
		return p, err
	}
	return parsed, nil
}

func shortTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
