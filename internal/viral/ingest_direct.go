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
	"time"
)

var (
	ingestURLInTextRe  = regexp.MustCompile(`https?://[^\s<>"'，。！？；：、（）【】《》「」『』]+`)
	ingestWxAuthorRe   = regexp.MustCompile(`(?is)<a[^>]+id=["']js_name["'][^>]*>(.*?)</a>`)
	ingestWxNicknameRe = regexp.MustCompile(`(?m)\bvar\s+nickname\s*=\s*htmlDecode\(\s*["']([^"']+)["']\s*\)`)
	ingestWxNickAltRe  = regexp.MustCompile(`(?m)\bvar\s+nickname\s*=\s*["']([^"']+)["']`)
	ingestDyIDPathRe   = regexp.MustCompile(`/(?:video|note|slides|share/video|share/note)/(\d{15,24})`)
	ingestDyIDQueryRe  = regexp.MustCompile(`(?:modal_id|aweme_id|item_ids)=(\d{15,24})`)
	ingestXhsHashTagRe = regexp.MustCompile(`#([^#\s\[\]]{1,24})(?:\[话题\]#)?`)
)

// ExtractURLFromText pulls the first HTTP/HTTPS URL out of arbitrary pasted text
// (including Douyin / Xiaohongshu / Bilibili / WeChat App share messages).
func ExtractURLFromText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	m := ingestURLInTextRe.FindString(s)
	if m == "" {
		return ""
	}
	m = strings.TrimRight(m, `.,;:!?)'"]}`)
	return strings.TrimSpace(m)
}

func isShortLinkHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	switch h {
	case "b23.tv", "xhslink.com", "v.douyin.com", "t.co", "youtu.be", "url.cn", "dwz.cn":
		return true
	}
	return strings.HasSuffix(h, ".xhslink.com") || strings.HasSuffix(h, ".douyin.com") && strings.HasPrefix(h, "v.")
}

// ExpandShortURL follows HTTP redirects for known short-link hosts and returns the final URL.
func ExpandShortURL(ctx context.Context, hc *http.Client, rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return rawURL
	}
	if !isShortLinkHost(u.Hostname()) {
		return rawURL
	}
	if hc == nil {
		hc = &http.Client{Timeout: 12 * time.Second}
	}
	// Copy client with a redirect cap while allowing Location inspection.
	clientCopy := *hc
	clientCopy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 8 {
			return http.ErrUseLastResponse
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return rawURL
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 Safari/604.1")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	resp, err := clientCopy.Do(req)
	if err != nil {
		return rawURL
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.Request != nil && resp.Request.URL != nil && resp.Request.URL.String() != "" {
		return resp.Request.URL.String()
	}
	if loc := strings.TrimSpace(resp.Header.Get("Location")); loc != "" {
		if resolved, rErr := u.Parse(loc); rErr == nil {
			return resolved.String()
		}
	}
	return rawURL
}

func extractWechatAuthorName(page string) string {
	if m := ingestWxAuthorRe.FindStringSubmatch(page); len(m) == 2 {
		if name := strings.TrimSpace(htmlFragmentToCleanText(m[1])); name != "" {
			return name
		}
	}
	if m := ingestWxNicknameRe.FindStringSubmatch(page); len(m) == 2 {
		if name := strings.TrimSpace(decodeWechatJSString(m[1])); name != "" {
			return name
		}
	}
	if m := ingestWxNickAltRe.FindStringSubmatch(page); len(m) == 2 {
		if name := strings.TrimSpace(decodeWechatJSString(m[1])); name != "" {
			return name
		}
	}
	if a := extractHTMLMetaContent(page, "author"); a != "" {
		return strings.TrimSpace(a)
	}
	return ""
}

// FetchWechatPostDirect extracts a single WeChat Official Account article or 小绿书 gallery directly.
func FetchWechatPostDirect(ctx context.Context, hc *http.Client, targetURL string) (*DeepFetchWorkerReport, error) {
	out := &DeepFetchWorkerReport{SourceURL: targetURL}
	if err := fetchWechatPostDeepDirect(ctx, hc, targetURL, out, nil); err != nil {
		return nil, err
	}
	return out, nil
}

// FetchBilibiliPostDirect extracts a single Bilibili video's full metadata, metrics, tags, and hot comments.
func FetchBilibiliPostDirect(ctx context.Context, hc *http.Client, targetURL string) (*DeepFetchWorkerReport, error) {
	out := &DeepFetchWorkerReport{SourceURL: targetURL, ContentType: ContentVideo}
	post := &RadarPost{
		Platform:     PlatformBilibili,
		SourceURL:    targetURL,
		CanonicalKey: CanonicalKeyFor(PlatformBilibili, targetURL, ""),
	}
	if err := fetchBilibiliPostDeepDirect(ctx, hc, post, out, nil); err != nil {
		return nil, err
	}
	return out, nil
}

// FetchYouTubePostDirect extracts a single YouTube video's title, author, description, transcript, metrics, and hot comments.
func FetchYouTubePostDirect(ctx context.Context, hc *http.Client, targetURL string) (*DeepFetchWorkerReport, error) {
	out := &DeepFetchWorkerReport{SourceURL: targetURL, ContentType: ContentVideo}
	post := &RadarPost{
		Platform:     PlatformYouTube,
		SourceURL:    targetURL,
		CanonicalKey: CanonicalKeyFor(PlatformYouTube, targetURL, ""),
	}
	if err := fetchYouTubePostDeepDirect(ctx, hc, post, out, nil); err != nil {
		return nil, err
	}
	return out, nil
}

// ==================== XIAOHONGSHU DIRECT SSR EXTRACTOR ====================

// FetchXiaohongshuPostDirect attempts a login-free direct fetch of a Xiaohongshu note page
// (works reliably when the URL carries a valid xsec_token, e.g. expanded from an App share link).
func FetchXiaohongshuPostDirect(ctx context.Context, hc *http.Client, targetURL string) (*DeepFetchWorkerReport, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 16 * time.Second}
	}
	expanded := ExpandShortURL(ctx, hc, targetURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, expanded, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Referer", "https://www.xiaohongshu.com/")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("访问小红书页面失败：%w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	finalURL := expanded
	if resp.Request != nil && resp.Request.URL != nil && resp.Request.URL.String() != "" {
		finalURL = resp.Request.URL.String()
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("小红书页面返回 HTTP %d", resp.StatusCode)
	}
	return ParseXiaohongshuNoteHTML(string(raw), finalURL)
}

// ParseXiaohongshuNoteHTML extracts structured note data from Xiaohongshu SSR window.__INITIAL_STATE__.
func ParseXiaohongshuNoteHTML(page, sourceURL string) (*DeepFetchWorkerReport, error) {
	if strings.Contains(page, "/website-login/captcha") ||
		strings.Contains(page, "当前笔记暂时无法浏览") ||
		strings.Contains(page, "你访问的页面不见了") {
		return nil, fmt.Errorf("小红书链接需要登录态或有效访问令牌")
	}

	var stateBlob string
	for _, marker := range []string{
		"window.__INITIAL_STATE__=",
		"window.__INITIAL_STATE__ =",
	} {
		if idx := strings.Index(page, marker); idx >= 0 {
			stateBlob = extractBalancedJSONObject(page[idx+len(marker):])
			if stateBlob != "" {
				break
			}
		}
	}
	if stateBlob == "" {
		return nil, fmt.Errorf("小红书页面未包含可解析的笔记数据（可能触发登录拦截）")
	}

	// Xiaohongshu embeds JS `undefined` values inside __INITIAL_STATE__; sanitize to valid JSON `null`.
	sanitized := regexp.MustCompile(`:\s*undefined\b`).ReplaceAllString(stateBlob, `: null`)
	var root map[string]any
	if err := json.Unmarshal([]byte(sanitized), &root); err != nil {
		return nil, fmt.Errorf("解析小红书笔记数据失败：%w", err)
	}

	noteMap := pickXhsNoteObject(root)
	if noteMap == nil {
		return nil, fmt.Errorf("小红书页面触发登录墙或未返回笔记正文")
	}

	out := &DeepFetchWorkerReport{
		SourceURL:   PreserveAccessURL(PlatformXiaohongshu, sourceURL),
		ContentType: ContentNote,
	}
	out.Title = strings.TrimSpace(mapString(noteMap, "title"))
	desc := strings.TrimSpace(mapString(noteMap, "desc"))
	if strings.EqualFold(mapString(noteMap, "type"), "video") {
		out.ContentType = ContentVideo
	}
	if userObj, ok := noteMap["user"].(map[string]any); ok {
		out.AuthorName = strings.TrimSpace(firstNonEmptyStr(mapString(userObj, "nickname"), mapString(userObj, "nickName")))
		out.AuthorAvatar = normalizeHTTPURL(firstNonEmptyStr(mapString(userObj, "avatar"), mapString(userObj, "image")))
	}
	if ts := mapInt64(noteMap, "time"); ts > 0 {
		if ts > 1e12 {
			ts /= 1000
		}
		out.PublishedAt = time.Unix(ts, 0).UTC().Format(time.RFC3339)
	}

	// Images
	seenImg := map[string]bool{}
	addImg := func(raw string) {
		u := normalizeHTTPURL(raw)
		if u == "" || len(out.MediaURLs) >= 24 {
			return
		}
		k := mediaAssetDedupKey(u)
		if seenImg[k] {
			return
		}
		seenImg[k] = true
		out.MediaURLs = append(out.MediaURLs, u)
	}
	if imgList, ok := noteMap["imageList"].([]any); ok {
		for _, item := range imgList {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			u := firstNonEmptyStr(mapString(m, "urlDefault"), mapString(m, "url"), mapString(m, "urlPre"))
			if u == "" {
				if infoList, ok := m["infoList"].([]any); ok {
					for _, info := range infoList {
						if im, ok := info.(map[string]any); ok {
							if cand := mapString(im, "url"); cand != "" {
								u = cand
								if strings.Contains(strings.ToUpper(mapString(im, "imageScene")), "DFT") {
									break
								}
							}
						}
					}
				}
			}
			addImg(u)
		}
	}
	if len(out.MediaURLs) > 0 {
		out.CoverURL = out.MediaURLs[0]
	}

	// Video stream
	if vidObj, ok := noteMap["video"].(map[string]any); ok {
		if mediaObj, ok := vidObj["media"].(map[string]any); ok {
			if streamObj, ok := mediaObj["stream"].(map[string]any); ok {
				for _, codec := range []string{"h264", "av1", "h265"} {
					if arr, ok := streamObj[codec].([]any); ok && len(arr) > 0 {
						if first, ok := arr[0].(map[string]any); ok {
							if vu := normalizeHTTPURL(firstNonEmptyStr(mapString(first, "masterUrl"), mapString(first, "url"))); vu != "" {
								out.VideoURL = vu
								out.ContentType = ContentVideo
								break
							}
						}
					}
				}
			}
		}
		if out.VideoURL == "" {
			if cons, ok := vidObj["consumer"].(map[string]any); ok {
				if key := strings.TrimLeft(strings.TrimSpace(mapString(cons, "originVideoKey")), "/"); key != "" {
					out.VideoURL = "https://sns-video-bd.xhscdn.com/" + key
					out.ContentType = ContentVideo
				}
			}
		}
	}

	// Tags
	seenTag := map[string]bool{}
	addTag := func(raw string) {
		t := strings.TrimSpace(strings.TrimLeft(raw, "#"))
		if t == "" || seenTag[strings.ToLower(t)] || len(out.Tags) >= 20 {
			return
		}
		seenTag[strings.ToLower(t)] = true
		out.Tags = append(out.Tags, trimRuneLen(t, 32))
	}
	if tagList, ok := noteMap["tagList"].([]any); ok {
		for _, item := range tagList {
			if tm, ok := item.(map[string]any); ok {
				addTag(mapString(tm, "name"))
			}
		}
	}
	for _, m := range ingestXhsHashTagRe.FindAllStringSubmatch(desc, -1) {
		if len(m) == 2 {
			addTag(m[1])
		}
	}

	// Clean `[话题]#` syntax in body
	cleanDesc := strings.ReplaceAll(desc, "[话题]#", "")
	switch {
	case out.Title != "" && cleanDesc != "":
		out.FullText = out.Title + "\n\n" + cleanDesc
		out.Summary = trimRuneLen(cleanDesc, 360)
	case cleanDesc != "":
		out.FullText = cleanDesc
		out.Summary = trimRuneLen(cleanDesc, 360)
		out.Title = trimRuneLen(strings.Split(cleanDesc, "\n")[0], 48)
	case out.Title != "":
		out.FullText = out.Title
		out.Summary = out.Title
	}

	// Metrics
	if inter, ok := noteMap["interactInfo"].(map[string]any); ok {
		out.Metrics = &Metrics{
			Likes:        ParseHumanCount(mapString(inter, "likedCount")),
			Collects:     ParseHumanCount(mapString(inter, "collectedCount")),
			Comments:     ParseHumanCount(mapString(inter, "commentCount")),
			Shares:       ParseHumanCount(mapString(inter, "shareCount")),
			ImageCount:   len(out.MediaURLs),
			MetricSource: "api",
		}
	} else {
		out.Metrics = &Metrics{ImageCount: len(out.MediaURLs), MetricSource: "api"}
	}

	if out.Title == "" && out.FullText == "" && len(out.MediaURLs) == 0 {
		return nil, fmt.Errorf("未能从小红书页面提取到有效内容")
	}
	return out, nil
}

func pickXhsNoteObject(root map[string]any) map[string]any {
	noteSection, ok := root["note"].(map[string]any)
	if !ok {
		return nil
	}
	detailMap, ok := noteSection["noteDetailMap"].(map[string]any)
	if !ok {
		return nil
	}
	if rawVal, ok := detailMap["_rawValue"].(map[string]any); ok {
		detailMap = rawVal
	}
	for _, entry := range detailMap {
		em, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if n, ok := em["note"].(map[string]any); ok && len(n) > 0 {
			if mapString(n, "title") != "" || mapString(n, "desc") != "" || n["imageList"] != nil {
				return n
			}
		}
	}
	return nil
}

// ==================== DOUYIN DIRECT MOBILE SHARE EXTRACTOR ====================

// ExtractDouyinAwemeID extracts the numeric aweme_id from a Douyin video/note URL.
func ExtractDouyinAwemeID(rawURL string) string {
	if m := ingestDyIDPathRe.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	if m := ingestDyIDQueryRe.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	return ""
}

// FetchDouyinPostDirect attempts a login-free fetch via Douyin's mobile share page (_ROUTER_DATA).
func FetchDouyinPostDirect(ctx context.Context, hc *http.Client, targetURL string) (*DeepFetchWorkerReport, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 16 * time.Second}
	}
	expanded := ExpandShortURL(ctx, hc, targetURL)
	awemeID := ExtractDouyinAwemeID(expanded)
	if awemeID == "" {
		return nil, fmt.Errorf("无法从抖音链接识别作品 ID")
	}

	mobileUA := "Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 Safari/604.1"
	shareURL := fmt.Sprintf("https://www.iesdouyin.com/share/video/%s/", awemeID)
	canonical := fmt.Sprintf("https://www.douyin.com/video/%s", awemeID)
	if strings.Contains(strings.ToLower(expanded), "/note/") || strings.Contains(strings.ToLower(expanded), "/slides/") {
		shareURL = fmt.Sprintf("https://www.iesdouyin.com/share/note/%s/", awemeID)
		canonical = fmt.Sprintf("https://www.douyin.com/note/%s", awemeID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shareURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mobileUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("访问抖音分享页失败：%w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("抖音分享页返回 HTTP %d", resp.StatusCode)
	}
	return ParseDouyinShareHTML(string(raw), canonical)
}

// ParseDouyinShareHTML extracts Douyin video/photo-note metadata, media, and metrics from window._ROUTER_DATA.
func ParseDouyinShareHTML(page, canonicalURL string) (*DeepFetchWorkerReport, error) {
	var blob string
	for _, marker := range []string{
		"window._ROUTER_DATA = ",
		"window._ROUTER_DATA=",
		"_ROUTER_DATA = ",
	} {
		if idx := strings.Index(page, marker); idx >= 0 {
			blob = extractBalancedJSONObject(page[idx+len(marker):])
			if blob != "" {
				break
			}
		}
	}
	if blob == "" {
		return nil, fmt.Errorf("抖音分享页未包含 _ROUTER_DATA（可能触发验证拦截）")
	}

	var root map[string]any
	if err := json.Unmarshal([]byte(blob), &root); err != nil {
		return nil, fmt.Errorf("解析抖音 _ROUTER_DATA 失败：%w", err)
	}
	item := findDouyinRouterItem(root)
	if item == nil {
		return nil, fmt.Errorf("抖音分享页未找到作品数据（可能为私密或已删除作品）")
	}

	out := &DeepFetchWorkerReport{
		SourceURL:   canonicalURL,
		ContentType: ContentVideo,
	}
	desc := strings.TrimSpace(mapString(item, "desc"))
	out.FullText = desc
	out.Summary = trimRuneLen(desc, 360)
	if desc != "" {
		out.Title = trimRuneLen(strings.Split(desc, "\n")[0], 80)
	}

	if author, ok := item["author"].(map[string]any); ok {
		out.AuthorName = strings.TrimSpace(mapString(author, "nickname"))
		out.AuthorAvatar = firstURLFromListMap(author["avatar_thumb"])
	}
	if ct := mapInt64(item, "create_time"); ct > 0 {
		out.PublishedAt = time.Unix(ct, 0).UTC().Format(time.RFC3339)
	}

	// Photo/carousel notes ("images" array)
	if imgs, ok := item["images"].([]any); ok && len(imgs) > 0 {
		out.ContentType = ContentNote
		for _, img := range imgs {
			if u := firstURLFromListMap(img); u != "" {
				out.MediaURLs = append(out.MediaURLs, u)
			}
		}
		if len(out.MediaURLs) > 0 {
			out.CoverURL = out.MediaURLs[0]
		}
	}

	// Video cover & play URL
	durSec := 0
	if vid, ok := item["video"].(map[string]any); ok {
		if out.CoverURL == "" {
			out.CoverURL = firstNonEmptyStr(
				firstURLFromListMap(vid["origin_cover"]),
				firstURLFromListMap(vid["cover"]),
				firstURLFromListMap(vid["dynamic_cover"]),
			)
			if out.CoverURL != "" && len(out.MediaURLs) == 0 {
				out.MediaURLs = []string{out.CoverURL}
			}
		}
		if playURL := firstURLFromListMap(vid["play_addr"]); playURL != "" {
			out.VideoURL = strings.Replace(playURL, "/playwm/", "/play/", 1)
		}
		if d := mapInt64(vid, "duration"); d > 0 {
			if d > 1000 {
				durSec = int(d / 1000)
			} else {
				durSec = int(d)
			}
		}
	}

	// Tags from text_extra or inline #hashtags
	seenTag := map[string]bool{}
	addTag := func(raw string) {
		t := strings.TrimSpace(strings.TrimLeft(raw, "#"))
		if t == "" || seenTag[strings.ToLower(t)] || len(out.Tags) >= 20 {
			return
		}
		seenTag[strings.ToLower(t)] = true
		out.Tags = append(out.Tags, trimRuneLen(t, 32))
	}
	if extras, ok := item["text_extra"].([]any); ok {
		for _, ex := range extras {
			if em, ok := ex.(map[string]any); ok {
				addTag(mapString(em, "hashtag_name"))
			}
		}
	}

	// Metrics
	if stats, ok := item["statistics"].(map[string]any); ok {
		out.Metrics = &Metrics{
			Views:        mapInt64(stats, "play_count"),
			Likes:        mapInt64(stats, "digg_count"),
			Collects:     mapInt64(stats, "collect_count"),
			Comments:     mapInt64(stats, "comment_count"),
			Shares:       mapInt64(stats, "share_count"),
			DurationSec:  durSec,
			ImageCount:   len(out.MediaURLs),
			MetricSource: "api",
		}
	} else {
		out.Metrics = &Metrics{DurationSec: durSec, ImageCount: len(out.MediaURLs), MetricSource: "api"}
	}

	if out.Title == "" && out.CoverURL == "" && out.VideoURL == "" {
		return nil, fmt.Errorf("未能从抖音作品数据提取有效内容")
	}
	return out, nil
}

func findDouyinRouterItem(node any) map[string]any {
	switch v := node.(type) {
	case map[string]any:
		if list, ok := v["item_list"].([]any); ok && len(list) > 0 {
			if first, ok := list[0].(map[string]any); ok {
				return first
			}
		}
		for _, child := range v {
			if found := findDouyinRouterItem(child); found != nil {
				return found
			}
		}
	case []any:
		for _, child := range v {
			if found := findDouyinRouterItem(child); found != nil {
				return found
			}
		}
	}
	return nil
}

func firstURLFromListMap(node any) string {
	m, ok := node.(map[string]any)
	if !ok {
		return ""
	}
	if arr, ok := m["url_list"].([]any); ok {
		for _, u := range arr {
			if s, ok := u.(string); ok {
				if norm := normalizeHTTPURL(s); norm != "" {
					return norm
				}
			}
		}
	}
	return ""
}

func mapString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return html.UnescapeString(x)
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	}
	return ""
}

func mapInt64(m map[string]any, key string) int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		return ParseHumanCount(x)
	}
	return 0
}
