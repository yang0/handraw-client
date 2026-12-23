package viral

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	defaultXFxAPIBase    = "https://api.fxtwitter.com"
	defaultXVxAPIBase    = "https://api.vxtwitter.com"
	defaultXDirectBase   = "https://d.fxtwitter.com"
	xVideoReferer        = "https://x.com/"
	xVideoUserAgent      = "HandrawClient/1.0 (+https://handraw-style.com)"
	xVideoBrowserUA      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	maxXMP4Bytes         = 200 << 20 // 200 MiB safety cap
	minXMP4Bytes         = 4096
)

var xStatusURLRe = regexp.MustCompile(`(?i)https?://(?:www\.|mobile\.|d\.)?(?:x|twitter|fxtwitter|vxtwitter|fixupx|fixvx)\.com/(?:i/web|([^/\s?#]+))/status/(\d+)`)

// XVideoOptions configures endpoints and test overrides for X/Twitter video resolution (#842).
type XVideoOptions struct {
	FxAPIBase            string
	VxAPIBase            string
	DirectBase           string
	ForceRefresh         bool
	AllowLoopbackForTest bool
}

// XVideoMeta carries resolved tweet metadata and highest-bitrate direct MP4 URL (#842).
type XVideoMeta struct {
	StatusID     string   `json:"statusId"`
	UserSeg      string   `json:"userSeg"`
	CanonicalURL string   `json:"canonicalUrl"`
	Service      string   `json:"service"` // fxtwitter | vxtwitter | fxtwitter_direct | direct_url
	VideoURL     string   `json:"videoUrl"`
	ThumbnailURL string   `json:"thumbnailUrl"`
	DurationSec  int      `json:"durationSec"`
	Title        string   `json:"title"`
	FullText     string   `json:"fullText"`
	AuthorName   string   `json:"authorName"`
	AuthorHandle string   `json:"authorHandle"`
	AuthorAvatar string   `json:"authorAvatar"`
	MediaURLs    []string `json:"mediaUrls"`
	PublishedAt  string   `json:"publishedAt"`
	Metrics      *Metrics `json:"metrics,omitempty"`
}

// ParseXStatusURL extracts (userSeg, statusID) from an X/Twitter status URL.
func ParseXStatusURL(rawURL string) (userSeg, statusID string, ok bool) {
	m := xStatusURLRe.FindStringSubmatch(strings.TrimSpace(rawURL))
	if len(m) != 3 || strings.TrimSpace(m[2]) == "" {
		return "", "", false
	}
	u := strings.TrimSpace(m[1])
	if u == "" {
		u = "i"
	}
	return u, strings.TrimSpace(m[2]), true
}

func isDirectMP4Candidate(rawURL, contentType, container string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return false
	}
	lowU := strings.ToLower(u)
	if strings.Contains(lowU, ".m3u8") {
		return false
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	cnt := strings.ToLower(strings.TrimSpace(container))
	if cnt == "m3u8" || strings.Contains(ct, "mpegurl") {
		return false
	}
	if cnt != "" && cnt != "mp4" {
		return false
	}
	if ct != "" && !strings.Contains(ct, "mp4") {
		return false
	}
	return true
}

func resolveXViaFxTwitter(ctx context.Context, hc *http.Client, base, userSeg, statusID string) (XVideoMeta, error) {
	ep := fmt.Sprintf("%s/%s/status/%s", strings.TrimRight(base, "/"), url.PathEscape(userSeg), url.PathEscape(statusID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
	if err != nil {
		return XVideoMeta{}, err
	}
	req.Header.Set("User-Agent", xVideoUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := hc.Do(req)
	if err != nil {
		return XVideoMeta{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return XVideoMeta{}, fmt.Errorf("fxtwitter HTTP %d", resp.StatusCode)
	}

	type fxFormat struct {
		URL         string `json:"url"`
		ContentType string `json:"content_type"`
		Container   string `json:"container"`
		Bitrate     int64  `json:"bitrate"`
	}
	type fxVideo struct {
		Type         string     `json:"type"`
		URL          string     `json:"url"`
		ThumbnailURL string     `json:"thumbnail_url"`
		Duration     float64    `json:"duration"`
		Format       string     `json:"format"`
		Formats      []fxFormat `json:"formats"`
		Variants     []fxFormat `json:"variants"`
	}
	type fxPhoto struct {
		URL string `json:"url"`
	}
	type fxMedia struct {
		Photos []fxPhoto `json:"photos"`
		Videos []fxVideo `json:"videos"`
		All    []fxVideo `json:"all"`
	}
	var payload struct {
		Code  int `json:"code"`
		Tweet *struct {
			ID        string `json:"id"`
			Text      string `json:"text"`
			CreatedTS int64  `json:"created_timestamp"`
			Likes     int64  `json:"likes"`
			Retweets  int64  `json:"retweets"`
			Replies   int64  `json:"replies"`
			Views     int64  `json:"views"`
			Bookmarks int64  `json:"bookmarks"`
			Author    struct {
				Name       string `json:"name"`
				ScreenName string `json:"screen_name"`
				AvatarURL  string `json:"avatar_url"`
			} `json:"author"`
			Media   *fxMedia `json:"media"`
			Article *struct {
				Title       string `json:"title"`
				PreviewText string `json:"preview_text"`
				CoverMedia  *struct {
					MediaInfo *struct {
						OriginalImgURL string `json:"original_img_url"`
					} `json:"media_info"`
				} `json:"cover_media"`
				Content *struct {
					Blocks []struct {
						Text string `json:"text"`
					} `json:"blocks"`
				} `json:"content"`
			} `json:"article"`
			Quote *struct {
				Text   string `json:"text"`
				Author struct {
					ScreenName string `json:"screen_name"`
				} `json:"author"`
				Media *fxMedia `json:"media"`
			} `json:"quote"`
		} `json:"tweet"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return XVideoMeta{}, err
	}
	if payload.Tweet == nil {
		return XVideoMeta{}, errors.New("fxtwitter 未返回推文数据")
	}

	tw := payload.Tweet
	pickBest := func(v fxVideo) (string, string, int) {
		bestURL := ""
		if isDirectMP4Candidate(v.URL, v.Format, "") {
			bestURL = strings.TrimSpace(v.URL)
		}
		var bestBitrate int64 = -1
		consider := func(list []fxFormat) {
			for _, vr := range list {
				if !isDirectMP4Candidate(vr.URL, vr.ContentType, vr.Container) {
					continue
				}
				u := strings.TrimSpace(vr.URL)
				if bestURL == "" || vr.Bitrate > bestBitrate {
					bestURL = u
					bestBitrate = vr.Bitrate
				}
			}
		}
		consider(v.Formats)
		consider(v.Variants)
		return bestURL, strings.TrimSpace(v.ThumbnailURL), int(v.Duration + 0.5)
	}
	pickFromMedia := func(m *fxMedia) (string, string, int) {
		if m == nil {
			return "", "", 0
		}
		for _, v := range m.Videos {
			if u, th, dur := pickBest(v); u != "" {
				return u, th, dur
			}
		}
		for _, v := range m.All {
			t := strings.ToLower(strings.TrimSpace(v.Type))
			if t == "video" || t == "gif" {
				if u, th, dur := pickBest(v); u != "" {
					return u, th, dur
				}
			}
		}
		return "", "", 0
	}

	videoURL, thumbURL, durSec := pickFromMedia(tw.Media)
	if videoURL == "" && tw.Quote != nil {
		videoURL, thumbURL, durSec = pickFromMedia(tw.Quote.Media)
	}

	var textParts []string
	var imgs []string
	seenImg := map[string]bool{}
	addImg := func(raw string) {
		u := normalizeHTTPURL(raw)
		if u == "" || seenImg[u] {
			return
		}
		seenImg[u] = true
		imgs = append(imgs, u)
	}
	title := ""
	if tw.Article != nil {
		if t := strings.TrimSpace(tw.Article.Title); t != "" {
			title = t
			textParts = append(textParts, t)
		}
		if tw.Article.CoverMedia != nil && tw.Article.CoverMedia.MediaInfo != nil {
			addImg(tw.Article.CoverMedia.MediaInfo.OriginalImgURL)
		}
		if tw.Article.Content != nil && len(tw.Article.Content.Blocks) > 0 {
			var blks []string
			for _, b := range tw.Article.Content.Blocks {
				if bt := strings.TrimSpace(b.Text); bt != "" {
					blks = append(blks, bt)
				}
			}
			if len(blks) > 0 {
				textParts = append(textParts, strings.Join(blks, "\n\n"))
			}
		} else if prev := strings.TrimSpace(tw.Article.PreviewText); prev != "" {
			textParts = append(textParts, prev)
		}
	}
	if txt := strings.TrimSpace(tw.Text); txt != "" {
		textParts = append(textParts, txt)
	}
	if tw.Media != nil {
		for _, ph := range tw.Media.Photos {
			addImg(ph.URL)
		}
		for _, vd := range tw.Media.Videos {
			addImg(vd.ThumbnailURL)
		}
	}
	if thumbURL != "" {
		addImg(thumbURL)
	}
	if tw.Quote != nil {
		if qt := strings.TrimSpace(tw.Quote.Text); qt != "" {
			if qa := strings.TrimSpace(tw.Quote.Author.ScreenName); qa != "" {
				textParts = append(textParts, fmt.Sprintf("[引用 @%s]\n%s", qa, qt))
			} else {
				textParts = append(textParts, "[引用推文]\n"+qt)
			}
		}
		if len(imgs) == 0 && tw.Quote.Media != nil {
			for _, ph := range tw.Quote.Media.Photos {
				addImg(ph.URL)
			}
		}
	}

	fullText := strings.TrimSpace(strings.Join(textParts, "\n\n"))
	if title == "" && fullText != "" {
		title = trimRuneLen(strings.TrimSpace(strings.Split(fullText, "\n")[0]), 90)
	}
	screen := firstNonEmptyStr(strings.TrimSpace(tw.Author.ScreenName), userSeg)
	pubAt := ""
	if tw.CreatedTS > 0 {
		pubAt = time.Unix(tw.CreatedTS, 0).UTC().Format(time.RFC3339)
	}
	if videoURL == "" && fullText == "" && len(imgs) == 0 {
		return XVideoMeta{}, errors.New("fxtwitter 未解析到有效内容")
	}

	return XVideoMeta{
		StatusID:     firstNonEmptyStr(strings.TrimSpace(tw.ID), statusID),
		UserSeg:      screen,
		CanonicalURL: fmt.Sprintf("https://x.com/%s/status/%s", firstNonEmptyStr(screen, "i"), firstNonEmptyStr(strings.TrimSpace(tw.ID), statusID)),
		Service:      "fxtwitter",
		VideoURL:     videoURL,
		ThumbnailURL: firstNonEmptyStr(normalizeHTTPURL(thumbURL), func() string { if len(imgs) > 0 { return imgs[0] }; return "" }()),
		DurationSec:  durSec,
		Title:        title,
		FullText:     fullText,
		AuthorName:   firstNonEmptyStr(strings.TrimSpace(tw.Author.Name), screen),
		AuthorHandle: screen,
		AuthorAvatar: normalizeHTTPURL(tw.Author.AvatarURL),
		MediaURLs:    imgs,
		PublishedAt:  pubAt,
		Metrics: &Metrics{
			Views:       tw.Views,
			Likes:       tw.Likes,
			Collects:    tw.Bookmarks,
			Comments:    tw.Replies,
			Shares:      tw.Retweets,
			DurationSec: durSec,
		},
	}, nil
}

func resolveXViaVxTwitter(ctx context.Context, hc *http.Client, base, userSeg, statusID string) (XVideoMeta, error) {
	ep := fmt.Sprintf("%s/%s/status/%s", strings.TrimRight(base, "/"), url.PathEscape(userSeg), url.PathEscape(statusID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
	if err != nil {
		return XVideoMeta{}, err
	}
	req.Header.Set("User-Agent", xVideoUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := hc.Do(req)
	if err != nil {
		return XVideoMeta{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return XVideoMeta{}, fmt.Errorf("vxtwitter HTTP %d", resp.StatusCode)
	}

	type vxMediaItem struct {
		Type           string `json:"type"`
		URL            string `json:"url"`
		ThumbnailURL   string `json:"thumbnail_url"`
		DurationMillis int64  `json:"duration_millis"`
	}
	var payload struct {
		TweetID       string        `json:"tweetID"`
		Text          string        `json:"text"`
		UserName      string        `json:"user_name"`
		UserScreen    string        `json:"user_screen_name"`
		UserProfile   string        `json:"user_profile_image_url"`
		DateEpoch     int64         `json:"date_epoch"`
		Likes         int64         `json:"likes"`
		Retweets      int64         `json:"retweets"`
		Replies       int64         `json:"replies"`
		MediaExtended []vxMediaItem `json:"media_extended"`
		QRT           *struct {
			Text          string        `json:"text"`
			MediaExtended []vxMediaItem `json:"media_extended"`
		} `json:"qrt"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return XVideoMeta{}, err
	}

	videoURL := ""
	thumbURL := ""
	durSec := 0
	var imgs []string
	seenImg := map[string]bool{}
	addImg := func(raw string) {
		u := normalizeHTTPURL(raw)
		if u == "" || seenImg[u] {
			return
		}
		seenImg[u] = true
		imgs = append(imgs, u)
	}
	scanMedia := func(list []vxMediaItem) {
		for _, me := range list {
			t := strings.ToLower(strings.TrimSpace(me.Type))
			if (t == "video" || t == "gif") && videoURL == "" && isDirectMP4Candidate(me.URL, "", "") {
				videoURL = strings.TrimSpace(me.URL)
				thumbURL = strings.TrimSpace(me.ThumbnailURL)
				if me.DurationMillis > 0 {
					durSec = int((me.DurationMillis + 500) / 1000)
				}
			} else if t == "image" || t == "photo" {
				addImg(me.URL)
			}
			if me.ThumbnailURL != "" {
				addImg(me.ThumbnailURL)
			}
		}
	}
	scanMedia(payload.MediaExtended)
	if videoURL == "" && payload.QRT != nil {
		scanMedia(payload.QRT.MediaExtended)
	}

	fullText := strings.TrimSpace(payload.Text)
	if videoURL == "" && fullText == "" && len(imgs) == 0 {
		return XVideoMeta{}, errors.New("vxtwitter 未解析到有效内容")
	}
	screen := firstNonEmptyStr(strings.TrimSpace(payload.UserScreen), userSeg)
	pubAt := ""
	if payload.DateEpoch > 0 {
		pubAt = time.Unix(payload.DateEpoch, 0).UTC().Format(time.RFC3339)
	}
	title := ""
	if fullText != "" {
		title = trimRuneLen(strings.TrimSpace(strings.Split(fullText, "\n")[0]), 90)
	}
	return XVideoMeta{
		StatusID:     firstNonEmptyStr(strings.TrimSpace(payload.TweetID), statusID),
		UserSeg:      screen,
		CanonicalURL: fmt.Sprintf("https://x.com/%s/status/%s", firstNonEmptyStr(screen, "i"), firstNonEmptyStr(strings.TrimSpace(payload.TweetID), statusID)),
		Service:      "vxtwitter",
		VideoURL:     videoURL,
		ThumbnailURL: firstNonEmptyStr(normalizeHTTPURL(thumbURL), func() string { if len(imgs) > 0 { return imgs[0] }; return "" }()),
		DurationSec:  durSec,
		Title:        title,
		FullText:     fullText,
		AuthorName:   firstNonEmptyStr(strings.TrimSpace(payload.UserName), screen),
		AuthorHandle: screen,
		AuthorAvatar: normalizeHTTPURL(payload.UserProfile),
		MediaURLs:    imgs,
		PublishedAt:  pubAt,
		Metrics: &Metrics{
			Likes:       payload.Likes,
			Comments:    payload.Replies,
			Shares:      payload.Retweets,
			DurationSec: durSec,
		},
	}, nil
}

// resolveXViaDirectRedirect probes d.fxtwitter.com (FixTweet direct-media redirect)
// without following redirects to extract a direct video.twimg.com MP4 Location URL.
func resolveXViaDirectRedirect(ctx context.Context, hc *http.Client, base, userSeg, statusID string) (XVideoMeta, error) {
	ep := fmt.Sprintf("%s/%s/status/%s", strings.TrimRight(base, "/"), url.PathEscape(userSeg), url.PathEscape(statusID))
	noRedir := *hc
	noRedir.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
	if err != nil {
		return XVideoMeta{}, err
	}
	// Discordbot UA triggers FixTweet's direct media 302 redirect straight to video.twimg.com.
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Discordbot/2.0; +https://discordapp.com)")
	req.Header.Set("Accept", "*/*")

	resp, err := noRedir.Do(req)
	if err != nil {
		return XVideoMeta{}, err
	}
	defer resp.Body.Close()
	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if loc == "" {
		return XVideoMeta{}, fmt.Errorf("fxtwitter direct HTTP %d 无重定向视频地址", resp.StatusCode)
	}
	if !isDirectMP4Candidate(loc, "", "") {
		return XVideoMeta{}, errors.New("fxtwitter direct 重定向地址非 MP4 视频")
	}
	lowLoc := strings.ToLower(loc)
	if !strings.Contains(lowLoc, ".mp4") && !strings.Contains(lowLoc, "video.twimg.com") {
		return XVideoMeta{}, errors.New("fxtwitter direct 重定向未指向视频流")
	}
	return XVideoMeta{
		StatusID:     statusID,
		UserSeg:      userSeg,
		CanonicalURL: fmt.Sprintf("https://x.com/%s/status/%s", firstNonEmptyStr(userSeg, "i"), statusID),
		Service:      "fxtwitter_direct",
		VideoURL:     loc,
	}, nil
}

// ResolveXVideoMeta resolves tweet metadata and the highest-bitrate direct MP4 URL
// via pure-Go multi-source fallback: FxTwitter -> VxTwitter -> d.fxtwitter.com redirect (#842).
func ResolveXVideoMeta(ctx context.Context, hc *http.Client, rawURL string, opts XVideoOptions) (XVideoMeta, error) {
	userSeg, statusID, ok := ParseXStatusURL(rawURL)
	if !ok {
		return XVideoMeta{}, errors.New("未能识别 X/Twitter 推文链接（示例：https://x.com/user/status/...）")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	fxBase := strings.TrimSpace(opts.FxAPIBase)
	if fxBase == "" && opts.FxAPIBase == "" {
		fxBase = defaultXFxAPIBase
	}
	vxBase := strings.TrimSpace(opts.VxAPIBase)
	if vxBase == "" && opts.VxAPIBase == "" {
		vxBase = defaultXVxAPIBase
	}
	dirBase := strings.TrimSpace(opts.DirectBase)
	if dirBase == "" && opts.DirectBase == "" {
		dirBase = defaultXDirectBase
	}
	// Allow callers/tests to explicitly disable a source using "-".
	if fxBase == "-" {
		fxBase = ""
	}
	if vxBase == "-" {
		vxBase = ""
	}
	if dirBase == "-" {
		dirBase = ""
	}

	var fallbackTextMeta *XVideoMeta
	var errs []string

	if fxBase != "" {
		if m, err := resolveXViaFxTwitter(ctx, hc, fxBase, userSeg, statusID); err == nil {
			if m.VideoURL != "" {
				return m, nil
			}
			cp := m
			fallbackTextMeta = &cp
		} else {
			errs = append(errs, err.Error())
		}
	}
	if vxBase != "" {
		if m, err := resolveXViaVxTwitter(ctx, hc, vxBase, userSeg, statusID); err == nil {
			if m.VideoURL != "" {
				if fallbackTextMeta != nil && m.FullText == "" {
					m.FullText = fallbackTextMeta.FullText
					m.Title = fallbackTextMeta.Title
				}
				return m, nil
			}
			if fallbackTextMeta == nil {
				cp := m
				fallbackTextMeta = &cp
			}
		} else {
			errs = append(errs, err.Error())
		}
	}
	if dirBase != "" {
		if m, err := resolveXViaDirectRedirect(ctx, hc, dirBase, userSeg, statusID); err == nil && m.VideoURL != "" {
			if fallbackTextMeta != nil {
				merged := *fallbackTextMeta
				merged.VideoURL = m.VideoURL
				merged.Service = m.Service
				return merged, nil
			}
			return m, nil
		} else if err != nil {
			errs = append(errs, err.Error())
		}
	}

	if fallbackTextMeta != nil {
		return *fallbackTextMeta, nil
	}
	if len(errs) == 0 {
		return XVideoMeta{}, errors.New("未配置可用的 X 视频解析通道")
	}
	return XVideoMeta{}, fmt.Errorf("解析 X 推文失败（%s）", strings.Join(errs, "；"))
}

func downloadXMP4Stream(ctx context.Context, hc *http.Client, videoURL, dstPath string, allowLoopback bool) (int64, error) {
	if !isSafePublicVideoURL(videoURL, allowLoopback) {
		return 0, errors.New("不允许下载非公开或内网视频地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, videoURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", xVideoBrowserUA)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Referer", xVideoReferer)

	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("下载 X 视频返回 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxXMP4Bytes {
		return 0, errors.New("X 视频超过本地缓存上限（200MB）")
	}

	limited := io.LimitReader(resp.Body, maxXMP4Bytes+1)
	head := make([]byte, 64)
	nHead, readErr := io.ReadFull(limited, head)
	if readErr != nil && readErr != io.ErrUnexpectedEOF && readErr != io.EOF {
		return 0, readErr
	}
	head = head[:nHead]
	if !isValidMP4Header(head) {
		return 0, errors.New("返回的不是有效的 MP4 视频流")
	}

	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	tmpFile, err := os.CreateTemp(dir, "x_vid_*.tmp")
	if err != nil {
		return 0, err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		_ = tmpFile.Close()
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	wn, err := tmpFile.Write(head)
	if err != nil {
		return 0, err
	}
	wr, err := io.Copy(tmpFile, limited)
	if err != nil {
		return 0, err
	}
	total := int64(wn) + wr
	if total > maxXMP4Bytes {
		return 0, errors.New("X 视频超过本地缓存上限（200MB）")
	}
	if total < minXMP4Bytes {
		return 0, errors.New("X 视频文件不完整，请重试")
	}
	if err := tmpFile.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return 0, err
	}
	cleanupTmp = false
	return total, nil
}

func existingValidXMP4Size(path string) (int64, bool) {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Size() < minXMP4Bytes {
		return 0, false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	buf := make([]byte, 32)
	n, _ := io.ReadFull(f, buf)
	if !isValidMP4Header(buf[:n]) {
		return 0, false
	}
	return fi.Size(), true
}

// DownloadXVideoMP4ToLocal resolves and downloads an X/Twitter video MP4 directly onto
// local disk under dstDir, validating ISO BMFF MP4 magic bytes and writing atomically (#842).
func DownloadXVideoMP4ToLocal(ctx context.Context, hc *http.Client, sourceURL, directVideoURL, dstDir string, opts XVideoOptions) (string, int64, XVideoMeta, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	if strings.TrimSpace(dstDir) == "" {
		return "", 0, XVideoMeta{}, errors.New("缺少本地视频缓存目录")
	}
	userSeg, statusID, hasStatus := ParseXStatusURL(sourceURL)
	directU := strings.TrimSpace(directVideoURL)
	if !hasStatus && directU == "" {
		return "", 0, XVideoMeta{}, errors.New("请提供有效的 X/Twitter 推文链接或视频直链")
	}

	cacheName := ""
	if hasStatus {
		cacheName = fmt.Sprintf("x_%s.mp4", statusID)
	} else {
		sum := sha256.Sum256([]byte(directU))
		cacheName = fmt.Sprintf("x_%s.mp4", hex.EncodeToString(sum[:8]))
	}
	dstPath := filepath.Join(dstDir, cacheName)

	if !opts.ForceRefresh {
		if sz, ok := existingValidXMP4Size(dstPath); ok {
			return dstPath, sz, XVideoMeta{
				StatusID:     statusID,
				UserSeg:      userSeg,
				CanonicalURL: strings.TrimSpace(sourceURL),
				Service:      "local_cache",
				VideoURL:     directU,
			}, nil
		}
	}

	// Fast path: if caller already has a direct MP4 URL (e.g. from earlier FxTwitter or GraphQL clip),
	// try downloading it directly first; if expired or non-MP4, fall through to fresh resolution.
	if directU != "" && isDirectMP4Candidate(directU, "", "") && strings.HasPrefix(strings.ToLower(directU), "http") {
		if sz, err := downloadXMP4Stream(ctx, hc, directU, dstPath, opts.AllowLoopbackForTest); err == nil {
			return dstPath, sz, XVideoMeta{
				StatusID:     statusID,
				UserSeg:      userSeg,
				CanonicalURL: strings.TrimSpace(sourceURL),
				Service:      "direct_url",
				VideoURL:     directU,
			}, nil
		}
	}

	if !hasStatus {
		return "", 0, XVideoMeta{}, errors.New("下载该 X 视频直链失败（直链可能已过期或网络代理未连通）")
	}

	meta, err := ResolveXVideoMeta(ctx, hc, sourceURL, opts)
	if err != nil {
		return "", 0, XVideoMeta{}, err
	}
	if strings.TrimSpace(meta.VideoURL) == "" {
		return "", 0, meta, errors.New("未在该 X 推文中检测到可下载的视频流（可能是纯图文贴、私密推文或需订阅权限）")
	}

	sz, dlErr := downloadXMP4Stream(ctx, hc, meta.VideoURL, dstPath, opts.AllowLoopbackForTest)
	if dlErr != nil {
		return "", 0, meta, dlErr
	}
	return dstPath, sz, meta, nil
}
