package viral

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	defaultYnvanParseURL   = "https://ynvan.com/api/parse"
	defaultMtotechParseURL = "https://v.mtotech.com/api/resolve"
	wechatChannelsReferer  = "https://channels.weixin.qq.com/"
	wechatChannelsUA       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	maxWechatMP4Bytes      = 500 << 20 // 500 MiB safety cap
	minWechatMP4Bytes      = 16 << 10  // 16 KiB minimum valid MP4
)

var (
	reWechatSphURLPath = regexp.MustCompile(`(?i)weixin\.qq\.com/sph/([A-Za-z0-9_-]{4,64})`)
	reWechatSphQueryID = regexp.MustCompile(`(?i)channels\.weixin\.qq\.com/finder-preview/pages/sph\b[^\s]*[?&]id=([A-Za-z0-9_-]{4,64})`)

	sphParseGateMu   sync.Mutex
	sphParseLastCall time.Time
)

// WechatChannelsVideoMeta holds metadata returned by free public sph parsers (#603).
type WechatChannelsVideoMeta struct {
	ShortID     string
	ShareURL    string
	VideoURL    string
	Referer     string
	Service     string // "ynvan" | "mtotech"
	Title       string
	Author      string
	CoverURL    string
	DurationSec int
	Width       int
	Height      int
}

// WechatChannelsDownloadOptions configures free WeChat Channels MP4 resolution and download (#603).
type WechatChannelsDownloadOptions struct {
	YnvanEndpoint        string
	MtotechEndpoint      string
	MaxRounds            int
	BackoffBase          time.Duration
	ForceRefresh         bool
	SkipRateLimit        bool
	AllowLoopbackForTest bool
}

// NormalizeWechatChannelsSphURL extracts the canonical https://weixin.qq.com/sph/<id>
// share URL and short ID from a WeChat Channels share link or preview link (#603).
func NormalizeWechatChannelsSphURL(raw string) (shareURL string, shortID string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	if m := reWechatSphURLPath.FindStringSubmatch(s); len(m) == 2 {
		id := strings.TrimSpace(m[1])
		return "https://weixin.qq.com/sph/" + id, id
	}
	if m := reWechatSphQueryID.FindStringSubmatch(s); len(m) == 2 {
		id := strings.TrimSpace(m[1])
		return "https://weixin.qq.com/sph/" + id, id
	}
	return "", ""
}

func waitSphRateLimit(ctx context.Context, skip bool) error {
	if skip {
		return nil
	}
	sphParseGateMu.Lock()
	defer sphParseGateMu.Unlock()
	const minSpacing = 1500 * time.Millisecond
	if !sphParseLastCall.IsZero() {
		wait := minSpacing - time.Since(sphParseLastCall)
		if wait > 0 {
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	sphParseLastCall = time.Now()
	return nil
}

func isSafePublicVideoURL(raw string, allowLoopback bool) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && (!allowLoopback || scheme != "http") {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	if allowLoopback && (host == "127.0.0.1" || host == "localhost" || host == "::1") {
		return true
	}
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return false
		}
	}
	return true
}

func parseWechatSphViaYnvan(ctx context.Context, hc *http.Client, endpoint, shareURL, shortID string) (WechatChannelsVideoMeta, int, error) {
	u := strings.TrimRight(endpoint, "?") + "?url=" + url.QueryEscape(shareURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return WechatChannelsVideoMeta{}, 0, err
	}
	req.Header.Set("User-Agent", wechatChannelsUA)
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return WechatChannelsVideoMeta{}, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return WechatChannelsVideoMeta{}, resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		return WechatChannelsVideoMeta{}, resp.StatusCode, fmt.Errorf("ynvan HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Code int `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			VideoURL     string  `json:"video_url"`
			Title        string  `json:"title"`
			CoverURL     string  `json:"cover_url"`
			Duration     float64 `json:"duration"`
			Width        int     `json:"width"`
			Height       int     `json:"height"`
			Author       struct {
				Name string `json:"name"`
			} `json:"author"`
			VideoHeaders map[string]string `json:"video_headers"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return WechatChannelsVideoMeta{}, resp.StatusCode, fmt.Errorf("ynvan 返回 JSON 无效：%w", err)
	}
	if parsed.Code != 200 {
		return WechatChannelsVideoMeta{}, resp.StatusCode, fmt.Errorf("ynvan code=%d %s", parsed.Code, strings.TrimSpace(parsed.Msg))
	}
	vurl := strings.TrimSpace(parsed.Data.VideoURL)
	if vurl == "" {
		return WechatChannelsVideoMeta{}, resp.StatusCode, errors.New("ynvan 未返回视频直链")
	}
	ref := wechatChannelsReferer
	if r := strings.TrimSpace(parsed.Data.VideoHeaders["Referer"]); r != "" {
		ref = r
	} else if r := strings.TrimSpace(parsed.Data.VideoHeaders["referer"]); r != "" {
		ref = r
	}
	return WechatChannelsVideoMeta{
		ShortID:     shortID,
		ShareURL:    shareURL,
		VideoURL:    vurl,
		Referer:     ref,
		Service:     "ynvan",
		Title:       strings.TrimSpace(parsed.Data.Title),
		Author:      strings.TrimSpace(parsed.Data.Author.Name),
		CoverURL:    strings.TrimSpace(parsed.Data.CoverURL),
		DurationSec: int(parsed.Data.Duration + 0.5),
		Width:       parsed.Data.Width,
		Height:      parsed.Data.Height,
	}, resp.StatusCode, nil
}

func parseWechatSphViaMtotech(ctx context.Context, hc *http.Client, endpoint, shareURL, shortID string) (WechatChannelsVideoMeta, int, error) {
	payload, _ := json.Marshal(map[string]string{"url": shareURL})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return WechatChannelsVideoMeta{}, 0, err
	}
	req.Header.Set("User-Agent", wechatChannelsUA)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return WechatChannelsVideoMeta{}, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return WechatChannelsVideoMeta{}, resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		return WechatChannelsVideoMeta{}, resp.StatusCode, fmt.Errorf("mtotech HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Data struct {
			H264URL     string `json:"h264_url"`
			H265URL     string `json:"h265_url"`
			VideoURL    string `json:"video_url"`
			Description string `json:"description"`
			Title       string `json:"title"`
			Author      string `json:"author"`
			CoverURL    string `json:"cover_url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return WechatChannelsVideoMeta{}, resp.StatusCode, fmt.Errorf("mtotech 返回 JSON 无效：%w", err)
	}
	vurl := strings.TrimSpace(parsed.Data.H264URL)
	if vurl == "" {
		vurl = strings.TrimSpace(parsed.Data.H265URL)
	}
	if vurl == "" {
		vurl = strings.TrimSpace(parsed.Data.VideoURL)
	}
	if vurl == "" {
		return WechatChannelsVideoMeta{}, resp.StatusCode, errors.New("mtotech 未返回视频直链")
	}
	title := strings.TrimSpace(parsed.Data.Description)
	if title == "" {
		title = strings.TrimSpace(parsed.Data.Title)
	}
	return WechatChannelsVideoMeta{
		ShortID:  shortID,
		ShareURL: shareURL,
		VideoURL: vurl,
		Referer:  wechatChannelsReferer,
		Service:  "mtotech",
		Title:    title,
		Author:   strings.TrimSpace(parsed.Data.Author),
		CoverURL: strings.TrimSpace(parsed.Data.CoverURL),
	}, resp.StatusCode, nil
}

// ResolveWechatChannelsFreeMP4 resolves a temporary signed MP4 URL for a public
// weixin.qq.com/sph/<id> link using dual free public parsers with serialized
// rate-limiting and 429 backoff (#603).
func ResolveWechatChannelsFreeMP4(ctx context.Context, hc *http.Client, rawURL string, opts WechatChannelsDownloadOptions) (WechatChannelsVideoMeta, error) {
	shareURL, shortID := NormalizeWechatChannelsSphURL(rawURL)
	if shareURL == "" || shortID == "" {
		return WechatChannelsVideoMeta{}, errors.New("未识别到微信视频号分享链接（示例：https://weixin.qq.com/sph/...）")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	ynvanURL := strings.TrimSpace(opts.YnvanEndpoint)
	if ynvanURL == "" {
		ynvanURL = defaultYnvanParseURL
	}
	mtotechURL := strings.TrimSpace(opts.MtotechEndpoint)
	if mtotechURL == "" {
		mtotechURL = defaultMtotechParseURL
	}
	maxRounds := opts.MaxRounds
	if maxRounds <= 0 {
		maxRounds = 2
	}
	backoffBase := opts.BackoffBase
	if backoffBase <= 0 {
		backoffBase = 3 * time.Second
	}

	type parserFn struct {
		name string
		fn   func(context.Context) (WechatChannelsVideoMeta, int, error)
	}
	parsers := []parserFn{
		{
			name: "ynvan",
			fn: func(c context.Context) (WechatChannelsVideoMeta, int, error) {
				return parseWechatSphViaYnvan(c, hc, ynvanURL, shareURL, shortID)
			},
		},
		{
			name: "mtotech",
			fn: func(c context.Context) (WechatChannelsVideoMeta, int, error) {
				return parseWechatSphViaMtotech(c, hc, mtotechURL, shareURL, shortID)
			},
		},
	}

	var errs []string
	for round := 0; round < maxRounds; round++ {
		roundSaw429 := false
		for _, p := range parsers {
			if err := waitSphRateLimit(ctx, opts.SkipRateLimit); err != nil {
				return WechatChannelsVideoMeta{}, err
			}
			meta, status, err := p.fn(ctx)
			if err == nil {
				if !isSafePublicVideoURL(meta.VideoURL, opts.AllowLoopbackForTest) {
					errs = append(errs, fmt.Sprintf("%s 返回非公开视频地址", p.name))
					continue
				}
				return meta, nil
			}
			if status == http.StatusTooManyRequests {
				roundSaw429 = true
			}
			errs = append(errs, err.Error())
		}
		if round+1 < maxRounds {
			delay := backoffBase * time.Duration(round+1)
			if roundSaw429 {
				delay = delay * 2
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return WechatChannelsVideoMeta{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return WechatChannelsVideoMeta{}, fmt.Errorf("免费视频号解析暂不可用（%s）", strings.Join(errs, "；"))
}

// isValidMP4Header checks that the first bytes contain an ISO BMFF ftyp box.
func isValidMP4Header(hdr []byte) bool {
	if len(hdr) < 12 {
		return false
	}
	if string(hdr[4:8]) == "ftyp" {
		return true
	}
	return bytes.Contains(hdr[:min(len(hdr), 32)], []byte("ftyp"))
}

func existingValidMP4Size(path string) (int64, bool) {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Size() < minWechatMP4Bytes {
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

// DownloadWechatChannelsMP4ToLocal resolves and downloads a playable unencrypted MP4
// for a public WeChat Channels share URL directly to local disk (pure Go, #603).
func DownloadWechatChannelsMP4ToLocal(ctx context.Context, hc *http.Client, rawURL, dstDir string, opts WechatChannelsDownloadOptions) (string, int64, WechatChannelsVideoMeta, error) {
	shareURL, shortID := NormalizeWechatChannelsSphURL(rawURL)
	if shareURL == "" || shortID == "" {
		return "", 0, WechatChannelsVideoMeta{}, errors.New("未识别到微信视频号分享链接（示例：https://weixin.qq.com/sph/...）")
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", 0, WechatChannelsVideoMeta{}, fmt.Errorf("创建本地视频目录失败：%w", err)
	}
	safeID := regexp.MustCompile(`[^A-Za-z0-9_-]+`).ReplaceAllString(shortID, "")
	if safeID == "" {
		safeID = "sph"
	}
	dstPath := filepath.Join(dstDir, "wxch_"+safeID+".mp4")
	if !opts.ForceRefresh {
		if sz, ok := existingValidMP4Size(dstPath); ok {
			return dstPath, sz, WechatChannelsVideoMeta{
				ShortID:  shortID,
				ShareURL: shareURL,
				Service:  "cache",
			}, nil
		}
	}

	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	meta, err := ResolveWechatChannelsFreeMP4(ctx, hc, shareURL, opts)
	if err != nil {
		return "", 0, WechatChannelsVideoMeta{}, err
	}

	ref := strings.TrimSpace(meta.Referer)
	if ref == "" {
		ref = wechatChannelsReferer
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", 0, meta, ctx.Err()
			case <-timer.C:
			}
		}
		total, dlErr := streamSignedMP4(ctx, hc, meta.VideoURL, ref, dstPath)
		if dlErr == nil {
			return dstPath, total, meta, nil
		}
		lastErr = dlErr
	}
	return "", 0, meta, fmt.Errorf("下载视频号 MP4 失败：%w", lastErr)
}

func streamSignedMP4(ctx context.Context, hc *http.Client, videoURL, referer, dstPath string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, videoURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", wechatChannelsUA)
	req.Header.Set("Referer", referer)
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("视频流返回 HTTP %d", resp.StatusCode)
	}

	partPath := dstPath + ".part"
	f, err := os.Create(partPath)
	if err != nil {
		return 0, err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(partPath)
	}

	// Read first 32 bytes to validate MP4 ftyp box before writing the full stream.
	hdr := make([]byte, 32)
	hn, hErr := io.ReadFull(resp.Body, hdr)
	if hErr != nil && !errors.Is(hErr, io.ErrUnexpectedEOF) {
		cleanup()
		return 0, fmt.Errorf("读取视频流头部失败：%w", hErr)
	}
	if !isValidMP4Header(hdr[:hn]) {
		cleanup()
		return 0, errors.New("返回内容非有效 MP4 视频流（可能直链已过期或被拦截）")
	}
	if _, err := f.Write(hdr[:hn]); err != nil {
		cleanup()
		return 0, err
	}

	copied, err := io.Copy(f, io.LimitReader(resp.Body, maxWechatMP4Bytes-int64(hn)))
	if err != nil {
		cleanup()
		return 0, err
	}
	total := int64(hn) + copied
	if total < minWechatMP4Bytes {
		cleanup()
		return 0, fmt.Errorf("下载的视频文件过小（%d 字节），疑似无效流", total)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(partPath)
		return 0, err
	}
	if err := os.Rename(partPath, dstPath); err != nil {
		_ = os.Remove(partPath)
		return 0, err
	}
	return total, nil
}
