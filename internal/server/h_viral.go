package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	viralDocKind       = "viral"
	maxViralImages     = 24
	maxViralImageBytes = 8 << 20
)

func parseAnyMetricCount(v any) int64 {
	switch x := v.(type) {
	case nil:
		return 0
	case float64:
		if x < 0 {
			return 0
		}
		return int64(x)
	case int64:
		if x < 0 {
			return 0
		}
		return x
	case int:
		if x < 0 {
			return 0
		}
		return int64(x)
	case json.Number:
		if n, err := x.Int64(); err == nil && n > 0 {
			return n
		}
		return viral.ParseHumanCount(x.String())
	case string:
		return viral.ParseHumanCount(x)
	default:
		return 0
	}
}

func parseAnyFloat(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0
		}
		return x
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0
		}
		return f
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
		return 0
	case string:
		s := strings.TrimSpace(x)
		s = strings.TrimSuffix(s, "%")
		s = strings.TrimPrefix(s, "+")
		s = strings.ReplaceAll(s, ",", "")
		s = strings.TrimSpace(s)
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
		return 0
	default:
		return 0
	}
}

func (s *Server) trackViralFeature(feature string, props map[string]any) {
	if s.Telemetry == nil {
		return
	}
	p := map[string]any{"feature": feature}
	for k, v := range props {
		p[k] = v
	}
	s.Telemetry.Track("client_feature_used", p)
}

func decodeViralItem(doc store.Doc) (viral.Item, bool) {
	var it viral.Item
	if err := json.Unmarshal(doc.Data, &it); err != nil {
		return viral.Item{}, false
	}
	if it.ID == "" {
		it.ID = doc.ID
	}
	if it.UpdatedAt == "" {
		it.UpdatedAt = doc.UpdatedAt
	}
	if it.CapturedAt == "" {
		it.CapturedAt = doc.CreatedAt
	}
	it.Platform = viral.NormalizePlatform(it.Platform)
	it.ContentType = viral.InferContentType(it.Platform, it.ContentType)
	if len(it.TopComments) > 0 {
		it.TopComments = viral.SanitizeRadarComments(it.TopComments)
	}
	return it, true
}

func (s *Server) invalidateViralCache() {
	s.viralCacheMu.Lock()
	s.viralCacheValid = false
	s.viralCacheItems = nil
	s.viralCacheGen = 0
	s.viralCacheMu.Unlock()
}

func (s *Server) loadAllViralItems() []viral.Item {
	if s.DB == nil {
		return nil
	}
	// Key on per-kind DocsKindVersion("viral") so writes to unrelated doc kinds
	// (e.g. canvas, article_meta) never bust the viral vault cache (#958).
	gen := s.DB.DocsKindVersion(viralDocKind)

	s.viralCacheMu.RLock()
	if s.viralCacheValid && s.viralCacheDB == s.DB && s.viralCacheGen == gen {
		cp := make([]viral.Item, len(s.viralCacheItems))
		copy(cp, s.viralCacheItems)
		s.viralCacheMu.RUnlock()
		return cp
	}
	s.viralCacheMu.RUnlock()

	s.viralCacheMu.Lock()
	defer s.viralCacheMu.Unlock()
	// Re-check under write lock in case another goroutine populated it.
	gen = s.DB.DocsKindVersion(viralDocKind)
	if s.viralCacheValid && s.viralCacheDB == s.DB && s.viralCacheGen == gen {
		cp := make([]viral.Item, len(s.viralCacheItems))
		copy(cp, s.viralCacheItems)
		return cp
	}

	docs, err := s.DB.ListDocs(viralDocKind, false)
	if err != nil {
		return nil
	}
	out := make([]viral.Item, 0, len(docs))
	for _, d := range docs {
		if it, ok := decodeViralItem(d); ok {
			out = append(out, it)
		}
	}
	s.viralCacheItems = make([]viral.Item, len(out))
	copy(s.viralCacheItems, out)
	s.viralCacheValid = true
	s.viralCacheDB = s.DB
	s.viralCacheGen = gen
	return out
}

func (s *Server) saveViralItem(it viral.Item) (viral.Item, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	if it.ID == "" {
		it.ID = "vh_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	}
	it.Schema = viral.SchemaItem
	it.Title = strings.TrimSpace(it.Title)
	it.Summary = strings.TrimSpace(it.Summary)
	it.SourceURL = viral.PreserveAccessURL(it.Platform, it.SourceURL)
	if it.Platform == "" || it.Platform == viral.PlatformOther {
		if it.SourceURL != "" {
			it.Platform = viral.InferPlatformFromURL(it.SourceURL)
		} else {
			it.Platform = viral.PlatformOther
		}
	} else {
		it.Platform = viral.NormalizePlatform(it.Platform)
	}
	it.ContentType = viral.InferContentType(it.Platform, it.ContentType)
	if it.Title == "" {
		it.Title = firstStr(firstNRunes(it.Summary, 40), firstNRunes(it.RawText, 40), "未命名爆款")
	}
	if it.CanonicalKey == "" {
		it.CanonicalKey = viral.CanonicalKeyFor(it.Platform, it.SourceURL, it.ID)
	}
	it.Tags = viral.NormalizeTags(it.Tags)
	if it.CapturedAt == "" {
		it.CapturedAt = now
	}
	it.UpdatedAt = now
	if it.CoverPath == "" && len(it.ImagePaths) > 0 {
		it.CoverPath = it.ImagePaths[0]
	}
	raw, err := json.Marshal(it)
	if err != nil {
		return viral.Item{}, err
	}
	if err := s.DB.PutDoc(&store.Doc{
		Kind:      viralDocKind,
		ID:        it.ID,
		Name:      it.Title,
		Data:      json.RawMessage(raw),
		CreatedAt: it.CapturedAt,
		UpdatedAt: it.UpdatedAt,
	}); err != nil {
		return viral.Item{}, err
	}
	s.invalidateViralCache()
	return it, nil
}

func persistViralImageBytes(raw []byte, prefix string) (string, error) {
	if len(raw) == 0 || len(raw) > maxViralImageBytes {
		return "", bad("图片体积无效或超过 8MB 限制")
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", bad("无法识别图片格式，仅支持 PNG/JPG/WebP/GIF")
	}
	ext := ".jpg"
	switch strings.ToLower(format) {
	case "png":
		ext = ".png"
	case "webp":
		ext = ".webp"
	case "gif":
		ext = ".gif"
	}
	dir := appdir.ViralMedia()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s_%s%s", prefix, strings.ReplaceAll(uuid.NewString(), "-", "")[:12], ext)
	dst := filepath.Join(dir, name)
	if err := os.WriteFile(dst, raw, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

func persistViralDataURL(dataURL, prefix string) (string, error) {
	raw, err := decodeAnyImageDataURL(dataURL)
	if err != nil {
		return "", err
	}
	return persistViralImageBytes(raw, prefix)
}

func decodeAnyImageDataURL(src string) ([]byte, error) {
	s := strings.TrimSpace(src)
	if !strings.HasPrefix(s, "data:image/") {
		return nil, bad("需要有效的图片 Data URL")
	}
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return nil, bad("图片 Data URL 格式无效")
	}
	meta := s[:comma]
	payload := s[comma+1:]
	if !strings.Contains(meta, ";base64") {
		return nil, bad("图片 Data URL 仅支持 base64 编码")
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, bad("图片 base64 解码失败")
	}
	return raw, nil
}

func copyTrustedLocalImageToViral(srcPath, prefix string) (string, error) {
	clean := filepath.Clean(strings.TrimSpace(srcPath))
	if clean == "" {
		return "", nil
	}
	rootClean := filepath.Clean(appdir.Root())
	viralDir := filepath.Clean(appdir.ViralMedia())
	if isSubPathOf(viralDir, clean) {
		if _, err := os.Stat(clean); err == nil {
			return clean, nil
		}
		return "", nil
	}
	// Only copy local files inside our own appdir root (e.g. cache/note-remix or works).
	if !isSubPathOf(rootClean, clean) {
		return "", nil
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return "", err
	}
	return persistViralImageBytes(raw, prefix)
}

func isSubPathOf(parent, target string) bool {
	rel, err := filepath.Rel(parent, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func refererForViralCover(host string) (referer string, preferDirect bool) {
	h := strings.ToLower(strings.TrimSpace(host))
	switch {
	case h == "hdslb.com" || strings.HasSuffix(h, ".hdslb.com") || h == "bilibili.com" || strings.HasSuffix(h, ".bilibili.com"):
		return "https://www.bilibili.com/", true
	case h == "zhimg.com" || strings.HasSuffix(h, ".zhimg.com") || h == "zhihu.com" || strings.HasSuffix(h, ".zhihu.com"):
		return "https://www.zhihu.com/", true
	case h == "qpic.cn" || strings.HasSuffix(h, ".qpic.cn") || h == "res.wx.qq.com" || strings.HasSuffix(h, ".wx.qq.com") || strings.HasSuffix(h, ".weixin.qq.com"):
		return "https://mp.weixin.qq.com/", true
	case h == "finder.video.qq.com" || strings.HasSuffix(h, ".finder.video.qq.com") || h == "qlogo.cn" || strings.HasSuffix(h, ".qlogo.cn") || h == "tc.qq.com" || strings.HasSuffix(h, ".tc.qq.com"):
		return "https://channels.weixin.qq.com/", true
	case strings.HasSuffix(h, ".douyinpic.com") || strings.HasSuffix(h, ".douyinvod.com") || strings.HasSuffix(h, ".bytevcloud.com") || strings.HasSuffix(h, ".zjcdn.com") || strings.HasSuffix(h, ".byteimg.com") || strings.HasSuffix(h, ".snssdk.com") || strings.HasSuffix(h, ".bytedance.com"):
		return "https://www.douyin.com/", true
	case h == "xhscdn.com" || strings.HasSuffix(h, ".xhscdn.com") || h == "xhscdn.net" || strings.HasSuffix(h, ".xhscdn.net") || h == "rednotecdn.com" || strings.HasSuffix(h, ".rednotecdn.com") || strings.HasSuffix(h, ".xiaohongshu.com"):
		return "https://www.xiaohongshu.com/", true
	case strings.HasSuffix(h, ".bilivideo.com") || strings.HasSuffix(h, ".bilivideo.cn") || strings.HasSuffix(h, ".acgvideo.com"):
		return "https://www.bilibili.com/", true
	case strings.HasSuffix(h, ".juejin.cn") || strings.HasSuffix(h, ".byteimg.com"):
		return "https://juejin.cn/", true
	case h == "doubanio.com" || strings.HasSuffix(h, ".doubanio.com"):
		return "https://movie.douban.com/", true
	case h == "huxiucdn.com" || strings.HasSuffix(h, ".huxiucdn.com"):
		return "https://www.huxiu.com/", true
	case h == "weread.qq.com" || strings.HasSuffix(h, ".weread.qq.com"):
		return "https://weread.qq.com/", true
	case h == "twimg.com" || strings.HasSuffix(h, ".twimg.com"):
		return "https://x.com/", false
	case h == "ytimg.com" || strings.HasSuffix(h, ".ytimg.com") || h == "ggpht.com" || strings.HasSuffix(h, ".ggpht.com"):
		return "https://www.youtube.com/", false
	case h == "alicdn.com" || strings.HasSuffix(h, ".alicdn.com") || h == "tbcdn.cn" || strings.HasSuffix(h, ".tbcdn.cn") || h == "taobaocdn.com" || strings.HasSuffix(h, ".taobaocdn.com"):
		return "https://item.taobao.com/", true
	case h == "media-amazon.com" || strings.HasSuffix(h, ".media-amazon.com") || h == "images-amazon.com" || strings.HasSuffix(h, ".images-amazon.com") || h == "ssl-images-amazon.com" || strings.HasSuffix(h, ".ssl-images-amazon.com"):
		return "https://www.amazon.com/", false
	default:
		return "", false
	}
}

func isPrivateOrLocalIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

var viralCoverLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

func isSafePublicCoverURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return nil, false
	}
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateOrLocalIP(ip) {
			return nil, false
		}
		return u, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ips, err := viralCoverLookupIPAddr(ctx, host)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return nil, false
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, false
		}
		return u, true
	}
	for _, ip := range ips {
		if isPrivateOrLocalIP(ip.IP) {
			return nil, false
		}
	}
	return u, true
}

const (
	viralCoverNegCacheTTL     = 8 * time.Minute
	viralCoverNegCacheMaxSize = 512
)

// viralUpstreamError distinguishes upstream 4xx (e.g. expired signed social CDN
// cover/video URLs returning 403/404/410) from genuine network/5xx errors (#906).
type viralUpstreamError struct {
	Status int
	Reason string
	Err    error
}

func (e *viralUpstreamError) Error() string {
	if e == nil {
		return ""
	}
	if e.Status > 0 {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Reason
}

func (e *viralUpstreamError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func isExpiredViralUpstreamStatus(status int) bool {
	return status == http.StatusForbidden || status == http.StatusNotFound || status == http.StatusGone
}

func clientStatusForExpiredViral(upstreamStatus int) int {
	if upstreamStatus == http.StatusGone {
		return http.StatusGone
	}
	return http.StatusNotFound
}

func classifyViralProxyErr(err error) string {
	if err == nil {
		return ""
	}
	if isRemoteTimeoutErr(err) {
		return "timeout"
	}
	return classifyRemoteProxyErr(err)
}

type viralCoverNegEntry struct {
	upstreamStatus int
	expiresAt      time.Time
}

var (
	viralCoverNegMu    sync.Mutex
	viralCoverNegCache = map[string]viralCoverNegEntry{}

	// viralCoverURLGuard enforces SSRF protection in production and may be
	// overridden in package-internal unit tests targeting httptest servers.
	viralCoverURLGuard = isSafePublicCoverURL

	// viralCoverAttemptTimeout controls the per-attempt timeout when fetching
	// remote social cover thumbnails (overridable in unit tests).
	viralCoverAttemptTimeout = 15 * time.Second

	viralDirectOnce sync.Once
	viralDirectTr   *http.Transport
)

func getViralDirectTransport() *http.Transport {
	viralDirectOnce.Do(func() {
		tr := netutil.NewTransport()
		tr.Proxy = nil
		viralDirectTr = tr
	})
	return viralDirectTr
}

func getViralCoverNegStatus(rawURL string) (int, bool) {
	now := time.Now()
	viralCoverNegMu.Lock()
	defer viralCoverNegMu.Unlock()
	ent, ok := viralCoverNegCache[rawURL]
	if !ok {
		return 0, false
	}
	if !now.Before(ent.expiresAt) {
		delete(viralCoverNegCache, rawURL)
		return 0, false
	}
	return ent.upstreamStatus, true
}

func recordViralCoverNegStatus(rawURL string, upstreamStatus int) {
	if !isExpiredViralUpstreamStatus(upstreamStatus) {
		return
	}
	now := time.Now()
	viralCoverNegMu.Lock()
	defer viralCoverNegMu.Unlock()
	if len(viralCoverNegCache) >= viralCoverNegCacheMaxSize {
		for k, ent := range viralCoverNegCache {
			if !now.Before(ent.expiresAt) {
				delete(viralCoverNegCache, k)
			}
		}
		if len(viralCoverNegCache) >= viralCoverNegCacheMaxSize {
			var oldestKey string
			var oldestExp time.Time
			for k, ent := range viralCoverNegCache {
				if oldestKey == "" || ent.expiresAt.Before(oldestExp) {
					oldestKey = k
					oldestExp = ent.expiresAt
				}
			}
			if oldestKey != "" {
				delete(viralCoverNegCache, oldestKey)
			}
		}
	}
	viralCoverNegCache[rawURL] = viralCoverNegEntry{
		upstreamStatus: upstreamStatus,
		expiresAt:      now.Add(viralCoverNegCacheTTL),
	}
}

// clearViralCoverNegStatus evicts negative-cached upstream 403/404 entries so
// force re-fetch and deep-fetch completion can immediately re-attempt fresh URLs (#918).
func clearViralCoverNegStatus(urls ...string) {
	if len(urls) == 0 {
		return
	}
	viralCoverNegMu.Lock()
	defer viralCoverNegMu.Unlock()
	for _, raw := range urls {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		delete(viralCoverNegCache, u)
		if strings.HasPrefix(u, "https://") {
			delete(viralCoverNegCache, "http://"+strings.TrimPrefix(u, "https://"))
		} else if strings.HasPrefix(u, "http://") {
			delete(viralCoverNegCache, "https://"+strings.TrimPrefix(u, "http://"))
		}
	}
}

func upgradeViralCoverScheme(u *url.URL) {
	if u == nil || u.Scheme != "http" {
		return
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasSuffix(host, ".hdslb.com") ||
		strings.HasSuffix(host, ".zhimg.com") ||
		strings.HasSuffix(host, ".qpic.cn") ||
		host == "res.wx.qq.com" || strings.HasSuffix(host, ".wx.qq.com") ||
		host == "xhscdn.net" || strings.HasSuffix(host, ".xhscdn.net") ||
		host == "xhscdn.com" || strings.HasSuffix(host, ".xhscdn.com") ||
		host == "rednotecdn.com" || strings.HasSuffix(host, ".rednotecdn.com") {
		u.Scheme = "https"
	}
}

func isRetryableViralCoverErr(err error) bool {
	var uErr *viralUpstreamError
	if !errors.As(err, &uErr) || uErr.Status > 0 {
		return false
	}
	switch uErr.Reason {
	case "timeout", "eof", "reset", "network", "tls":
		return true
	default:
		return false
	}
}

func fetchViralCoverBytesOnce(ctx context.Context, targetURL, referer string, useDirect bool, timeout time.Duration) ([]byte, string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var hc *http.Client
	if useDirect {
		hc = &http.Client{Timeout: timeout, Transport: getViralDirectTransport()}
	} else {
		hc = netutil.NewClient(timeout)
	}
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "image/webp,image/apng,image/*,*/*;q=0.8")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", &viralUpstreamError{Reason: classifyViralProxyErr(err), Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", &viralUpstreamError{Status: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxViralImageBytes))
	if err != nil {
		return nil, "", &viralUpstreamError{Reason: classifyViralProxyErr(err), Err: err}
	}
	if len(raw) == 0 {
		return nil, "", &viralUpstreamError{Reason: "empty", Err: fmt.Errorf("读取封面失败")}
	}
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if !strings.HasPrefix(ct, "image/") {
		detected := detectRemoteImageMIME(raw)
		if !strings.HasPrefix(detected, "image/") {
			return nil, "", &viralUpstreamError{Reason: "non-image", Err: bad("远程地址返回的不是有效图片")}
		}
		ct = detected
	}
	return raw, ct, nil
}

func fetchViralCoverBytes(ctx context.Context, rawURL string) ([]byte, string, error) {
	rawURL = viral.NormalizeEcommerceImageURL(rawURL)
	u, ok := viralCoverURLGuard(rawURL)
	if !ok {
		return nil, "", &apiError{Status: http.StatusForbidden, Msg: "不允许代理该封面地址"}
	}
	// Upgrade known HTTP-only return URLs (such as Bilibili http://i1.hdslb.com or
	// Xiaohongshu http://sns-img-hw.xhscdn.net) to HTTPS (#910).
	upgradeViralCoverScheme(u)
	host := strings.ToLower(u.Hostname())
	referer, preferDirect := refererForViralCover(host)
	timeout := viralCoverAttemptTimeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	target := u.String()
	raw, ct, err := fetchViralCoverBytesOnce(ctx, target, referer, preferDirect, timeout)
	if err == nil || ctx.Err() != nil || !isRetryableViralCoverErr(err) {
		return raw, ct, err
	}
	// One automatic retry on transient timeout/EOF/reset: flip transport mode
	// (direct <-> system/configured proxy) in case the first route stalled.
	return fetchViralCoverBytesOnce(ctx, target, referer, !preferDirect, timeout)
}

func downloadCoverToViral(ctx context.Context, rawURL string) string {
	raw, _, err := fetchViralCoverBytes(ctx, rawURL)
	if err != nil {
		return ""
	}
	p, err := persistViralImageBytes(raw, "cover")
	if err != nil {
		return ""
	}
	return p
}

func viralCoverCacheKey(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	return hex.EncodeToString(sum[:16])
}

func viralCoverCachePaths(rawURL string) (cacheDir, cacheFile, metaFile string) {
	key := viralCoverCacheKey(rawURL)
	cacheDir = filepath.Join(appdir.Cache(), "viral-covers")
	cacheFile = filepath.Join(cacheDir, key+".img")
	metaFile = filepath.Join(cacheDir, key+".ct")
	return cacheDir, cacheFile, metaFile
}

func viralCoverThumbPath(cacheDir, rawURL string, width int) string {
	key := viralCoverCacheKey(rawURL)
	return filepath.Join(cacheDir, fmt.Sprintf("%s_w%d.jpg", key, width))
}

func parseCoverTargetWidth(raw string) int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	w, err := strconv.Atoi(s)
	if err != nil || w <= 0 {
		return 0
	}
	if w < 120 {
		return 120
	}
	if w > 1200 {
		return 1200
	}
	return w
}

func resizeViralCoverJPEG(raw []byte, targetW int) ([]byte, bool) {
	if len(raw) == 0 || targetW <= 0 {
		return nil, false
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, false
	}
	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 || srcW <= targetW {
		// Never upscale small covers; caller serves original bytes.
		return nil, false
	}
	dstH := max(1, int(math.Round(float64(srcH)*float64(targetW)/float64(srcW))))
	dst := image.NewRGBA(image.Rect(0, 0, targetW, dstH))
	xdraw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, xdraw.Src)
	xdraw.BiLinear.Scale(dst, dst.Bounds(), img, bounds, xdraw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func etagMatches(ifNoneMatch, etag string) bool {
	inm := strings.TrimSpace(ifNoneMatch)
	if inm == "" || etag == "" {
		return false
	}
	if inm == "*" {
		return true
	}
	normTarget := strings.TrimPrefix(etag, "W/")
	for _, part := range strings.Split(inm, ",") {
		cand := strings.TrimSpace(part)
		if cand == "*" || cand == etag || strings.TrimPrefix(cand, "W/") == normTarget {
			return true
		}
	}
	return false
}

func writeViralCoverResponse(w http.ResponseWriter, r *http.Request, data []byte, ct string) {
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func writeCoverCacheFileAtomic(dst string, data []byte, perm os.FileMode) {
	dir := filepath.Dir(dst)
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".cover_*.tmp")
	if err != nil {
		_ = os.WriteFile(dst, data, perm)
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		_ = os.WriteFile(dst, data, perm)
	}
}

var viralCoverPrecacheSem = make(chan struct{}, 3)

// cacheViralCoverToDisk fetches a single remote social cover and persists it into
// cache/viral-covers if not already cached locally (#910).
func cacheViralCoverToDisk(ctx context.Context, rawURL string) bool {
	u := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return false
	}
	cacheDir, cacheFile, metaFile := viralCoverCachePaths(u)
	if st, err := os.Stat(cacheFile); err == nil && st.Size() > 0 {
		return true
	}
	if _, neg := getViralCoverNegStatus(u); neg {
		return false
	}
	raw, ct, err := fetchViralCoverBytes(ctx, u)
	if err != nil || len(raw) == 0 {
		var uErr *viralUpstreamError
		if errors.As(err, &uErr) && isExpiredViralUpstreamStatus(uErr.Status) {
			recordViralCoverNegStatus(u, uErr.Status)
		}
		return false
	}
	if os.MkdirAll(cacheDir, 0o755) != nil {
		return false
	}
	_ = os.WriteFile(cacheFile, raw, 0o600)
	_ = os.WriteFile(metaFile, []byte(ct), 0o600)
	return true
}

// precacheViralCovers freezes freshly ingested signed CDN covers (XHS/Douyin/WeChat)
// into local cache/viral-covers with bounded concurrency (max 3) before URLs expire (#910).
func precacheViralCovers(ctx context.Context, urls []string) int {
	const maxPerBatch = 32
	seen := make(map[string]bool, len(urls))
	queue := make([]string, 0, min(len(urls), maxPerBatch))
	for _, raw := range urls {
		u := strings.TrimSpace(raw)
		if (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) || seen[u] {
			continue
		}
		seen[u] = true
		_, cacheFile, _ := viralCoverCachePaths(u)
		if st, err := os.Stat(cacheFile); err == nil && st.Size() > 0 {
			continue
		}
		queue = append(queue, u)
		if len(queue) >= maxPerBatch {
			break
		}
	}
	if len(queue) == 0 {
		return 0
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	cached := 0
	for _, u := range queue {
		select {
		case <-ctx.Done():
			wg.Wait()
			return cached
		case viralCoverPrecacheSem <- struct{}{}:
		}
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			defer func() { <-viralCoverPrecacheSem }()
			fctx, cancel := context.WithTimeout(ctx, 18*time.Second)
			ok := cacheViralCoverToDisk(fctx, target)
			cancel()
			if ok {
				mu.Lock()
				cached++
				mu.Unlock()
			}
		}(u)
	}
	wg.Wait()
	return cached
}

func (s *Server) precacheViralCoversAsync(urls []string) {
	if testing.Testing() || len(urls) == 0 {
		return
	}
	copied := append([]string(nil), urls...)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if precacheViralCovers(ctx, copied) > 0 && s.ViralRadar != nil {
			s.ViralRadar.InvalidateCoverCacheStats()
		}
	}()
}

// viralCoverProxy serves remote social-platform cover thumbnails with proper
// anti-hotlink Referer headers, optional ?w=<120..1200> thumbnail resize caching,
// ETag/304 validation, and local disk caching under cache/viral-covers.
func (s *Server) viralCoverProxy(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("u"))
	if rawURL == "" {
		http.Error(w, "missing u", http.StatusBadRequest)
		return
	}
	targetW := parseCoverTargetWidth(r.URL.Query().Get("w"))
	cacheDir, cacheFile, metaFile := viralCoverCachePaths(rawURL)

	if targetW > 0 {
		thumbFile := viralCoverThumbPath(cacheDir, rawURL, targetW)
		if thumbData, err := os.ReadFile(thumbFile); err == nil && len(thumbData) > 0 {
			writeViralCoverResponse(w, r, thumbData, "image/jpeg")
			return
		}
	}

	var (
		raw []byte
		ct  string
	)
	if data, err := os.ReadFile(cacheFile); err == nil && len(data) > 0 {
		raw = data
		ct = "image/jpeg"
		if b, e := os.ReadFile(metaFile); e == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "image/") {
			ct = strings.TrimSpace(string(b))
		}
	} else {
		if negUpStatus, ok := getViralCoverNegStatus(rawURL); ok {
			w.Header().Set("X-Handraw-Cache", "neg-hit")
			w.Header().Set("X-Handraw-Upstream-Status", strconv.Itoa(negUpStatus))
			w.Header().Set("Cache-Control", "private, max-age=300")
			http.Error(w, "cover expired or unavailable", clientStatusForExpiredViral(negUpStatus))
			return
		}

		var err error
		raw, ct, err = fetchViralCoverBytes(r.Context(), rawURL)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			var ae *apiError
			if errors.As(err, &ae) && ae.Status > 0 {
				http.Error(w, ae.Msg, ae.Status)
				return
			}
			var uErr *viralUpstreamError
			if errors.As(err, &uErr) {
				if isExpiredViralUpstreamStatus(uErr.Status) {
					recordViralCoverNegStatus(rawURL, uErr.Status)
					w.Header().Set("X-Handraw-Upstream-Status", strconv.Itoa(uErr.Status))
					w.Header().Set("Cache-Control", "private, max-age=300")
					http.Error(w, "cover expired or unavailable", clientStatusForExpiredViral(uErr.Status))
					return
				}
				if uErr.Status > 0 {
					w.Header().Set("X-Handraw-Upstream-Status", strconv.Itoa(uErr.Status))
				} else if uErr.Reason != "" {
					w.Header().Set("X-Handraw-Upstream-Status", uErr.Reason)
				}
			}
			http.Error(w, "cover unavailable", http.StatusBadGateway)
			return
		}
		if os.MkdirAll(cacheDir, 0o755) == nil {
			_ = os.WriteFile(cacheFile, raw, 0o600)
			_ = os.WriteFile(metaFile, []byte(ct), 0o600)
			if s.ViralRadar != nil {
				s.ViralRadar.InvalidateCoverCacheStats()
			}
		}
	}

	if targetW > 0 {
		if resized, ok := resizeViralCoverJPEG(raw, targetW); ok && len(resized) > 0 {
			writeCoverCacheFileAtomic(viralCoverThumbPath(cacheDir, rawURL, targetW), resized, 0o600)
			writeViralCoverResponse(w, r, resized, "image/jpeg")
			return
		}
	}
	writeViralCoverResponse(w, r, raw, ct)
}

// viralVideoProxy streams remote social-platform MP4/video URLs with anti-hotlink Referer
// headers and full HTTP Range passthrough so HTML5 <video controls> can play and seek cleanly (#521).
func (s *Server) viralVideoProxy(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("u"))
	if rawURL == "" {
		http.Error(w, "missing u", http.StatusBadRequest)
		return
	}
	u, ok := viralCoverURLGuard(rawURL)
	if !ok {
		http.Error(w, "forbidden video url", http.StatusForbidden)
		return
	}
	host := strings.ToLower(u.Hostname())
	referer, preferDirect := refererForViralCover(host)
	var hc *http.Client
	if preferDirect {
		hc = &http.Client{Timeout: 0, Transport: getViralDirectTransport()}
	} else {
		hc = netutil.NewClient(0)
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		http.Error(w, "bad video url", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "*/*")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if rng := strings.TrimSpace(r.Header.Get("Range")); rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := hc.Do(req)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if reason := classifyViralProxyErr(err); reason != "" {
			w.Header().Set("X-Handraw-Upstream-Status", reason)
		}
		http.Error(w, "video unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		w.Header().Set("X-Handraw-Upstream-Status", strconv.Itoa(resp.StatusCode))
		if isExpiredViralUpstreamStatus(resp.StatusCode) {
			http.Error(w, fmt.Sprintf("video expired or unavailable (HTTP %d)", resp.StatusCode), clientStatusForExpiredViral(resp.StatusCode))
			return
		}
		http.Error(w, fmt.Sprintf("video upstream HTTP %d", resp.StatusCode), http.StatusBadGateway)
		return
	}
	ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
	lowCT := strings.ToLower(ct)
	if ct == "" || (!strings.HasPrefix(lowCT, "video/") && !strings.HasPrefix(lowCT, "application/octet-stream") && !strings.HasPrefix(lowCT, "binary/")) {
		// Reject HTML error/login pages masquerading as 200 OK.
		if strings.Contains(lowCT, "text/html") || strings.Contains(lowCT, "application/json") {
			w.Header().Set("X-Handraw-Upstream-Status", "non-video")
			http.Error(w, "invalid video content-type", http.StatusBadGateway)
			return
		}
		ct = "video/mp4"
	}
	w.Header().Set("Content-Type", ct)
	if ar := resp.Header.Get("Accept-Ranges"); ar != "" {
		w.Header().Set("Accept-Ranges", ar)
	} else {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		w.Header().Set("Content-Range", cr)
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		w.Header().Set("Content-Length", cl)
	}
	w.Header().Set("Cache-Control", "private, max-age=1800")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// ---------- Vault CRUD & Clip Endpoints ----------

type transcriptSearchHit struct {
	StartMs int    `json:"startMs"`
	Snippet string `json:"snippet"`
}

func findTranscriptMatch(tr *viral.Transcript, queryLower string) *transcriptSearchHit {
	if tr == nil || queryLower == "" {
		return nil
	}
	makeSnippet := func(src string) string {
		clean := strings.Join(strings.Fields(strings.TrimSpace(src)), " ")
		if clean == "" {
			return ""
		}
		low := strings.ToLower(clean)
		pos := strings.Index(low, queryLower)
		if pos < 0 {
			return ""
		}
		prefixRunes := []rune(clean[:pos])
		matchLen := len([]rune(queryLower))
		allRunes := []rune(clean)
		start := max(0, len(prefixRunes)-22)
		end := min(len(allRunes), len(prefixRunes)+matchLen+30)
		snip := string(allRunes[start:end])
		if start > 0 {
			snip = "…" + snip
		}
		if end < len(allRunes) {
			snip += "…"
		}
		return snip
	}
	for _, seg := range tr.Segments {
		if strings.Contains(strings.ToLower(seg.Text), queryLower) {
			return &transcriptSearchHit{
				StartMs: seg.StartMs,
				Snippet: makeSnippet(seg.Text),
			}
		}
	}
	for _, candidate := range []string{tr.CleanScript, tr.RawText, tr.Hook, strings.Join(tr.KeyPoints, " · ")} {
		if snip := makeSnippet(candidate); snip != "" {
			return &transcriptSearchHit{StartMs: 0, Snippet: snip}
		}
	}
	return nil
}

func viralItemHasTranscript(it viral.Item) bool {
	if it.Transcript == nil {
		return false
	}
	return strings.TrimSpace(it.Transcript.RawText) != "" ||
		strings.TrimSpace(it.Transcript.CleanScript) != "" ||
		len(it.Transcript.Segments) > 0
}

func viralItemIsAnalyzed(it viral.Item) bool {
	if it.Analysis == nil {
		return false
	}
	return strings.TrimSpace(it.Analysis.HookFormula) != "" ||
		strings.TrimSpace(it.Analysis.WhyItWorked) != "" ||
		len(it.Analysis.Structure) > 0 ||
		strings.TrimSpace(it.Analysis.VisualStyleNotes) != "" ||
		strings.TrimSpace(it.Analysis.CuratorNote) != "" ||
		strings.TrimSpace(it.Analysis.AnalyzedAt) != ""
}

func parseViralSortTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func viralItemPublishedSortKey(it viral.Item) (time.Time, bool, string) {
	raw := firstStr(strings.TrimSpace(it.PublishedAt), strings.TrimSpace(it.CapturedAt), strings.TrimSpace(it.UpdatedAt))
	ts, ok := parseViralSortTime(raw)
	return ts, ok, raw
}

func (s *Server) viralList(_ http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	platform := strings.ToLower(strings.TrimSpace(q.Get("platform")))
	contentType := strings.ToLower(strings.TrimSpace(q.Get("contentType")))
	folder := strings.TrimSpace(q.Get("folder"))
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))
	sortBy := strings.ToLower(strings.TrimSpace(q.Get("sort")))
	favOnly := q.Get("favorite") == "1" || q.Get("favorite") == "true"
	hasTranscriptOnly := q.Get("hasTranscript") == "1" || strings.EqualFold(q.Get("hasTranscript"), "true")
	analyzedOnly := q.Get("analyzed") == "1" || strings.EqualFold(q.Get("analyzed"), "true")
	digestFilter := strings.ToLower(strings.TrimSpace(q.Get("digestStatus")))
	offset, _ := strconv.Atoi(strings.TrimSpace(q.Get("offset")))
	if offset < 0 {
		offset = 0
	}
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	if limit < 0 {
		limit = 0
	}

	all := s.loadAllViralItems()
	platformCounts := map[string]int{}
	foldersMap := map[string]int{}
	digestStats := map[string]int{
		"total":         len(all),
		"digested":      0,
		"reused":        0,
		"evergreen":     0,
		"archived":      0,
		"analyzed":      0,
		"hasTranscript": 0,
		"unorganized":   0,
	}
	for _, it := range all {
		platformCounts[it.Platform]++
		if it.Folder != "" {
			foldersMap[it.Folder]++
		} else {
			digestStats["unorganized"]++
		}
		hasAna := viralItemIsAnalyzed(it)
		if hasAna {
			digestStats["analyzed"]++
		}
		if viralItemHasTranscript(it) {
			digestStats["hasTranscript"]++
		}
		ds := strings.ToLower(strings.TrimSpace(it.DigestStatus))
		if ds == "reused" || len(it.UsedInRefs) > 0 {
			digestStats["reused"]++
			digestStats["digested"]++
		} else if ds == "evergreen" {
			digestStats["evergreen"]++
			digestStats["digested"]++
		} else if ds == "archived" {
			digestStats["archived"]++
			digestStats["digested"]++
		} else if hasAna || strings.TrimSpace(it.ReuseSummary) != "" {
			digestStats["digested"]++
		}
	}

	filtered := make([]viral.Item, 0, len(all))
	transcriptMatches := map[string]transcriptSearchHit{}
	for _, it := range all {
		if platform != "" && platform != "all" && it.Platform != platform {
			continue
		}
		if contentType != "" && contentType != "all" {
			switch contentType {
			case "image":
				if it.ContentType != "image" && it.ContentType != viral.ContentNote && it.ContentType != viral.ContentGallery {
					continue
				}
			default:
				if it.ContentType != contentType {
					continue
				}
			}
		}
		if folder != "" && it.Folder != folder {
			continue
		}
		if favOnly && !it.Favorite {
			continue
		}
		if hasTranscriptOnly && !viralItemHasTranscript(it) {
			continue
		}
		if analyzedOnly && !viralItemIsAnalyzed(it) {
			continue
		}
		if digestFilter != "" && digestFilter != "all" {
			ds := strings.ToLower(strings.TrimSpace(it.DigestStatus))
			switch digestFilter {
			case "undigested":
				if ds == "reused" || ds == "evergreen" || ds == "archived" || len(it.UsedInRefs) > 0 {
					continue
				}
			case "reused":
				if ds != "reused" && len(it.UsedInRefs) == 0 {
					continue
				}
			default:
				if ds != digestFilter {
					continue
				}
			}
		}
		if search != "" {
			var extra strings.Builder
			if it.Transcript != nil {
				extra.WriteString(" ")
				extra.WriteString(it.Transcript.RawText)
				extra.WriteString(" ")
				extra.WriteString(it.Transcript.CleanScript)
				extra.WriteString(" ")
				extra.WriteString(it.Transcript.Hook)
				if len(it.Transcript.KeyPoints) > 0 {
					extra.WriteString(" ")
					extra.WriteString(strings.Join(it.Transcript.KeyPoints, " "))
				}
			}
			for _, cm := range it.TopComments {
				extra.WriteString(" ")
				extra.WriteString(cm.Content)
			}
			hay := strings.ToLower(it.Title + " " + it.Summary + " " + it.RawText + " " + it.AuthorName + " " + it.Notes + " " + strings.Join(it.Tags, " ") + extra.String())
			if !strings.Contains(hay, search) {
				continue
			}
			if hit := findTranscriptMatch(it.Transcript, search); hit != nil {
				transcriptMatches[it.ID] = *hit
			}
		}
		filtered = append(filtered, it)
	}

	sort.Slice(filtered, func(i, j int) bool {
		switch sortBy {
		case "published":
			ti, oki, si := viralItemPublishedSortKey(filtered[i])
			tj, okj, sj := viralItemPublishedSortKey(filtered[j])
			if oki && okj && !ti.Equal(tj) {
				return ti.After(tj)
			}
			if si != sj {
				return si > sj
			}
		case "likes":
			if filtered[i].Metrics.Likes != filtered[j].Metrics.Likes {
				return filtered[i].Metrics.Likes > filtered[j].Metrics.Likes
			}
		case "views":
			if filtered[i].Metrics.Views != filtered[j].Metrics.Views {
				return filtered[i].Metrics.Views > filtered[j].Metrics.Views
			}
		case "heat":
			hi := max(filtered[i].Metrics.Heat, filtered[i].Metrics.Likes*10+filtered[i].Metrics.Collects*15+filtered[i].Metrics.Views)
			hj := max(filtered[j].Metrics.Heat, filtered[j].Metrics.Likes*10+filtered[j].Metrics.Collects*15+filtered[j].Metrics.Views)
			if hi != hj {
				return hi > hj
			}
		}
		if filtered[i].UpdatedAt != filtered[j].UpdatedAt {
			return filtered[i].UpdatedAt > filtered[j].UpdatedAt
		}
		return filtered[i].ID > filtered[j].ID
	})

	filteredTotal := len(filtered)
	page := filtered
	hasMore := false
	if limit > 0 {
		if offset >= filteredTotal {
			page = []viral.Item{}
		} else {
			end := offset + limit
			if end > filteredTotal {
				end = filteredTotal
			}
			page = filtered[offset:end]
			hasMore = end < filteredTotal
		}
	} else if offset > 0 {
		if offset >= filteredTotal {
			page = []viral.Item{}
		} else {
			page = filtered[offset:]
		}
	}

	folders := make([]string, 0, len(foldersMap))
	for f := range foldersMap {
		folders = append(folders, f)
	}
	sort.Strings(folders)

	out := map[string]any{
		"items":          page,
		"total":          len(all),
		"filteredTotal":  filteredTotal,
		"offset":         offset,
		"limit":          limit,
		"hasMore":        hasMore,
		"platformCounts": platformCounts,
		"folders":        folders,
		"folderCounts":   foldersMap,
		"digestStats":    digestStats,
	}
	if len(transcriptMatches) > 0 {
		out["transcriptMatches"] = transcriptMatches
	}
	return out, nil
}

type viralUpsertReq struct {
	Platform        string               `json:"platform"`
	ContentType     string               `json:"contentType"`
	CanonicalKey    string               `json:"canonicalKey"`
	Title           string               `json:"title"`
	Summary         string               `json:"summary"`
	RawText         string               `json:"rawText"`
	SourceURL       string               `json:"sourceUrl"`
	AuthorName      string               `json:"authorName"`
	AuthorHandle    string               `json:"authorHandle"`
	CoverURL        string               `json:"coverUrl"`
	VideoURL        string               `json:"videoUrl"`
	VideoPath       string               `json:"videoPath"`
	CoverDataURL    string               `json:"coverDataUrl"`
	Images          []string             `json:"images"`          // data:image/... strings
	RemoteImageURLs []string             `json:"remoteImageUrls"` // remote image URLs downloaded into vault (#518)
	LocalImagePaths []string             `json:"localImagePaths"` // paths under appdir (e.g. from remix.js)
	TopComments     []viral.RadarComment `json:"topComments"`     // captured top/hot comments (#528)
	EvidenceDataURL string               `json:"evidenceDataUrl"`
	PublishedAt     string               `json:"publishedAt"`
	Category        string               `json:"category"`
	Folder          string               `json:"folder"`
	Tags            []string             `json:"tags"`
	Notes           string               `json:"notes"`
	IngestMode      string               `json:"ingestMode"`
	SourceExtID     string               `json:"sourceExtId"`
	Metrics         *viral.Metrics       `json:"metrics"`
	Likes           any                  `json:"likes"`
	Collects        any                  `json:"collects"`
	Comments        any                  `json:"comments"`
	Shares          any                  `json:"shares"`
	Views           any                  `json:"views"`
	Followers       any                  `json:"followers"`
	Heat            any                  `json:"heat"`
	DurationSec     int                  `json:"durationSec"`
	ImageCount      int                  `json:"imageCount"`
	Analysis        *viral.Analysis      `json:"analysis"`
	Extra           map[string]any       `json:"extra"`
}

func sanitizeViralComments(in []viral.RadarComment) []viral.RadarComment {
	if len(in) == 0 {
		return nil
	}
	out := make([]viral.RadarComment, 0, min(len(in), 30))
	seen := make(map[string]int, len(in))
	for _, cm := range in {
		content := strings.TrimSpace(cm.Content)
		if viral.IsJunkViralComment(content) {
			continue
		}
		content = firstNRunes(content, 500)
		key := strings.ToLower(content)
		author := firstNRunes(strings.TrimSpace(cm.Author), 48)
		likes := cm.Likes
		if likes < 0 {
			likes = 0
		}
		t := firstNRunes(strings.TrimSpace(cm.Time), 64)
		if idx, exists := seen[key]; exists {
			if out[idx].Author == "" && author != "" {
				out[idx].Author = author
			}
			if likes > out[idx].Likes {
				out[idx].Likes = likes
			}
			if out[idx].Time == "" && t != "" {
				out[idx].Time = t
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, viral.RadarComment{
			Author:  author,
			Content: content,
			Likes:   likes,
			Time:    t,
		})
		if len(out) >= 30 {
			break
		}
	}
	return out
}

func mergeViralComments(existing, incoming []viral.RadarComment) []viral.RadarComment {
	if len(incoming) == 0 {
		return existing
	}
	combined := make([]viral.RadarComment, 0, len(incoming)+len(existing))
	combined = append(combined, incoming...)
	combined = append(combined, existing...)
	return sanitizeViralComments(combined)
}

func (s *Server) upsertViralFromRequest(ctx context.Context, req viralUpsertReq, defaultIngest string) (viral.Item, bool, error) {
	platform := viral.NormalizePlatform(req.Platform)
	if (platform == "" || platform == viral.PlatformOther) && req.SourceURL != "" {
		platform = viral.InferPlatformFromURL(req.SourceURL)
	}
	contentType := viral.InferContentType(platform, req.ContentType)
	cleanURL := viral.PreserveAccessURL(platform, req.SourceURL)
	ck := strings.TrimSpace(req.CanonicalKey)
	if ck == "" && cleanURL != "" {
		ck = viral.CanonicalKeyFor(platform, cleanURL, "")
	}

	var existing *viral.Item
	if ck != "" {
		for _, it := range s.loadAllViralItems() {
			if it.CanonicalKey == ck {
				cp := it
				existing = &cp
				break
			}
		}
	}

	var imgPaths []string
	for _, p := range req.LocalImagePaths {
		if len(imgPaths) >= maxViralImages {
			break
		}
		if saved, err := copyTrustedLocalImageToViral(p, "img"); err == nil && saved != "" {
			imgPaths = append(imgPaths, saved)
		}
	}
	for _, dataURL := range req.Images {
		if len(imgPaths) >= maxViralImages {
			break
		}
		if saved, err := persistViralDataURL(dataURL, "img"); err == nil && saved != "" {
			imgPaths = append(imgPaths, saved)
		}
	}
	for _, remoteU := range req.RemoteImageURLs {
		if len(imgPaths) >= 12 || len(imgPaths) >= maxViralImages {
			break
		}
		if viral.IsNonImageWechatMediaURL(remoteU) {
			continue
		}
		if saved := downloadCoverToViral(ctx, remoteU); saved != "" {
			imgPaths = append(imgPaths, saved)
		}
	}

	existingCoverAlive := existing != nil && viralMediaFileAlive(existing.CoverPath)
	coverPath := ""
	if strings.TrimSpace(req.CoverDataURL) != "" {
		if saved, err := persistViralDataURL(req.CoverDataURL, "cover"); err == nil {
			coverPath = saved
		}
	}
	if coverPath == "" && len(imgPaths) > 0 {
		coverPath = imgPaths[0]
	}
	if coverPath == "" && strings.TrimSpace(req.CoverURL) != "" && !existingCoverAlive {
		coverPath = downloadCoverToViral(ctx, req.CoverURL)
	}

	evidencePath := ""
	if strings.TrimSpace(req.EvidenceDataURL) != "" {
		if saved, err := persistViralDataURL(req.EvidenceDataURL, "evidence"); err == nil {
			evidencePath = saved
		}
	}

	var m viral.Metrics
	if req.Metrics != nil {
		m = *req.Metrics
	}
	if v := parseAnyMetricCount(req.Likes); v > 0 {
		m.Likes = v
	}
	if v := parseAnyMetricCount(req.Collects); v > 0 {
		m.Collects = v
	}
	if v := parseAnyMetricCount(req.Comments); v > 0 {
		m.Comments = v
	}
	if v := parseAnyMetricCount(req.Shares); v > 0 {
		m.Shares = v
	}
	if v := parseAnyMetricCount(req.Views); v > 0 {
		m.Views = v
	}
	if v := parseAnyMetricCount(req.Followers); v > 0 {
		m.Followers = v
	}
	if v := parseAnyMetricCount(req.Heat); v > 0 {
		m.Heat = v
	}
	if req.DurationSec > 0 {
		m.DurationSec = req.DurationSec
	}
	if req.ImageCount > 0 {
		m.ImageCount = req.ImageCount
	} else if len(imgPaths) > 0 && m.ImageCount == 0 {
		m.ImageCount = len(imgPaths)
	}
	ingest := firstStr(strings.TrimSpace(req.IngestMode), defaultIngest, "manual")
	if m.MetricSource == "" {
		m.MetricSource = ingest
	}

	topComments := sanitizeViralComments(req.TopComments)

	merged := false
	var item viral.Item
	if existing != nil {
		merged = true
		item = *existing
		if strings.TrimSpace(req.Title) != "" {
			item.Title = strings.TrimSpace(req.Title)
		}
		if strings.TrimSpace(req.Summary) != "" {
			item.Summary = strings.TrimSpace(req.Summary)
		}
		if strings.TrimSpace(req.RawText) != "" {
			item.RawText = strings.TrimSpace(req.RawText)
		}
		if strings.TrimSpace(req.AuthorName) != "" {
			item.AuthorName = strings.TrimSpace(req.AuthorName)
		}
		if strings.TrimSpace(req.AuthorHandle) != "" {
			item.AuthorHandle = strings.TrimSpace(req.AuthorHandle)
		}
		if coverPath != "" {
			item.CoverPath = coverPath
		} else if !existingCoverAlive {
			item.CoverPath = ""
			for _, p := range item.ImagePaths {
				if viralMediaFileAlive(p) {
					item.CoverPath = p
					break
				}
			}
		}
		if strings.TrimSpace(req.CoverURL) != "" {
			item.CoverURL = strings.TrimSpace(req.CoverURL)
		}
		if strings.TrimSpace(req.VideoURL) != "" {
			item.VideoURL = strings.TrimSpace(req.VideoURL)
			item.ContentType = viral.ContentVideo
		}
		if strings.TrimSpace(req.VideoPath) != "" {
			item.VideoPath = strings.TrimSpace(req.VideoPath)
			item.ContentType = viral.ContentVideo
		}
		if contentType == viral.ContentVideo && item.ContentType != viral.ContentVideo {
			item.ContentType = viral.ContentVideo
		}
		if strings.TrimSpace(cleanURL) != "" {
			item.SourceURL = cleanURL
		}
		if len(imgPaths) > 0 {
			item.ImagePaths = imgPaths
		}
		if len(topComments) > 0 {
			item.TopComments = mergeViralComments(item.TopComments, topComments)
		}
		if evidencePath != "" {
			item.EvidencePath = evidencePath
		}
		if strings.TrimSpace(req.Category) != "" {
			item.Category = strings.TrimSpace(req.Category)
		}
		if strings.TrimSpace(req.Folder) != "" {
			item.Folder = strings.TrimSpace(req.Folder)
		}
		if len(req.Tags) > 0 {
			item.Tags = viral.NormalizeTags(append(item.Tags, req.Tags...))
		}
		if strings.TrimSpace(req.Notes) != "" {
			item.Notes = strings.TrimSpace(req.Notes)
		}
		if m.Views > 0 {
			item.Metrics.Views = m.Views
		}
		if m.Likes > 0 {
			item.Metrics.Likes = m.Likes
		}
		if m.Collects > 0 {
			item.Metrics.Collects = m.Collects
		}
		if m.Comments > 0 {
			item.Metrics.Comments = m.Comments
		}
		if m.Shares > 0 {
			item.Metrics.Shares = m.Shares
		}
		if m.Followers > 0 {
			item.Metrics.Followers = m.Followers
		}
		if m.Rank > 0 {
			item.Metrics.Rank = m.Rank
		}
		if m.GrowthPct != 0 {
			item.Metrics.GrowthPct = m.GrowthPct
		}
		if m.Heat > 0 {
			item.Metrics.Heat = m.Heat
		}
		if m.DurationSec > 0 {
			item.Metrics.DurationSec = m.DurationSec
		}
		if m.ImageCount > 0 {
			item.Metrics.ImageCount = m.ImageCount
		}
		if req.Analysis != nil {
			item.Analysis = req.Analysis
		}
		if len(req.Extra) > 0 {
			if item.Extra == nil {
				item.Extra = map[string]any{}
			}
			for k, v := range req.Extra {
				item.Extra[k] = v
			}
		}
	} else {
		item = viral.Item{
			CanonicalKey: ck,
			Platform:     platform,
			ContentType:  contentType,
			Title:        strings.TrimSpace(req.Title),
			Summary:      strings.TrimSpace(req.Summary),
			RawText:      strings.TrimSpace(req.RawText),
			SourceURL:    cleanURL,
			AuthorName:   strings.TrimSpace(req.AuthorName),
			AuthorHandle: strings.TrimSpace(req.AuthorHandle),
			CoverPath:    coverPath,
			CoverURL:     strings.TrimSpace(req.CoverURL),
			VideoURL:     strings.TrimSpace(req.VideoURL),
			VideoPath:    strings.TrimSpace(req.VideoPath),
			ImagePaths:   imgPaths,
			TopComments:  topComments,
			EvidencePath: evidencePath,
			PublishedAt:  strings.TrimSpace(req.PublishedAt),
			Category:     strings.TrimSpace(req.Category),
			Folder:       strings.TrimSpace(req.Folder),
			Tags:         req.Tags,
			Notes:        strings.TrimSpace(req.Notes),
			IngestMode:   ingest,
			SourceExtID:  strings.TrimSpace(req.SourceExtID),
			Metrics:      m,
			Analysis:     req.Analysis,
			Extra:        req.Extra,
		}
	}

	if !merged && strings.TrimSpace(req.ContentType) == "" {
		if strings.TrimSpace(item.VideoPath) != "" || strings.TrimSpace(item.VideoURL) != "" {
			item.ContentType = viral.ContentVideo
		} else if len(item.ImagePaths) > 1 {
			item.ContentType = viral.ContentGallery
		}
	}

	if strings.TrimSpace(item.Title) == "" && strings.TrimSpace(item.Summary) == "" && strings.TrimSpace(item.RawText) == "" && item.CoverPath == "" && item.VideoPath == "" && item.SourceURL == "" {
		return viral.Item{}, false, bad("请至少提供标题、链接、描述、封面图或视频")
	}
	saved, err := s.saveViralItem(item)
	if err != nil {
		return viral.Item{}, false, err
	}
	s.Emit("viral", map[string]any{"action": "saved", "id": saved.ID, "merged": merged})
	s.trackViralFeature("viral_clip_saved", map[string]any{
		"platform":    saved.Platform,
		"contentType": saved.ContentType,
		"ingestMode":  ingest,
	})
	return saved, merged, nil
}

func (s *Server) viralCreate(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req viralUpsertReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	item, merged, err := s.upsertViralFromRequest(r.Context(), req, "manual")
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "item": item, "merged": merged}, nil
}

// viralUploadImage accepts a single raw image body (PNG/JPG/WebP/GIF, <= 8 MiB)
// and saves it into appdir.ViralMedia() so multi-image manual uploads stay well
// within the JSON payload limit of POST /api/viral (#669).
func (s *Server) viralUploadImage(w http.ResponseWriter, r *http.Request) (any, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxViralImageBytes+1)
	defer r.Body.Close()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, bad("读取图片失败（单张不能超过 8MB）：" + err.Error())
	}
	dst, err := persistViralImageBytes(raw, "img")
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "path": dst, "size": len(raw)}, nil
}

const maxViralVideoBytes = 200 << 20 // 200 MiB cap for locally cached video files (#527, #571)

var viralVideoCacheInFlight sync.Map

// downloadRemoteVideoToViral fetches a public remote MP4/WebM URL directly onto the user's
// local disk under appdir.ViralMedia(), validating video magic bytes and writing atomically (#571).
func downloadRemoteVideoToViral(ctx context.Context, rawURL string) (string, int64, error) {
	u, ok := isSafePublicCoverURL(rawURL)
	if !ok {
		return "", 0, bad("不允许缓存该视频地址")
	}
	host := strings.ToLower(u.Hostname())
	referer, preferDirect := refererForViralCover(host)
	var hc *http.Client
	if preferDirect {
		tr := netutil.NewTransport()
		tr.Proxy = nil
		hc = &http.Client{Timeout: 0, Transport: tr}
	} else {
		hc = netutil.NewClient(0)
	}
	return downloadRemoteVideoWithClient(ctx, hc, u.String(), referer)
}

func downloadRemoteVideoWithClient(ctx context.Context, hc *http.Client, targetURL, referer string) (string, int64, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 0}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "*/*")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("视频下载返回 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxViralVideoBytes {
		return "", 0, fmt.Errorf("视频超过本地缓存上限（200MB）")
	}

	limited := io.LimitReader(resp.Body, maxViralVideoBytes+1)
	head := make([]byte, 64)
	nHead, readErr := io.ReadFull(limited, head)
	if readErr != nil && readErr != io.ErrUnexpectedEOF && readErr != io.EOF {
		return "", 0, readErr
	}
	head = head[:nHead]
	if len(head) < 16 {
		return "", 0, fmt.Errorf("视频流过短或为空")
	}
	ext, ok := detectViralVideoExt(head, resp.Header.Get("Content-Type"))
	if !ok {
		return "", 0, fmt.Errorf("返回的不是有效视频流")
	}

	dir := appdir.ViralMedia()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	tmpFile, err := os.CreateTemp(dir, "vid_dl_*.tmp")
	if err != nil {
		return "", 0, err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		_ = tmpFile.Close()
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	writtenHead, err := tmpFile.Write(head)
	if err != nil {
		return "", 0, err
	}
	writtenRest, err := io.Copy(tmpFile, limited)
	if err != nil {
		return "", 0, err
	}
	totalBytes := int64(writtenHead) + writtenRest
	if totalBytes > maxViralVideoBytes {
		return "", 0, fmt.Errorf("视频超过本地缓存上限（200MB）")
	}
	if totalBytes < 1024 {
		return "", 0, fmt.Errorf("视频文件不完整，已忽略")
	}
	if err := tmpFile.Close(); err != nil {
		return "", 0, err
	}

	name := fmt.Sprintf("vid_%s%s", strings.ReplaceAll(uuid.NewString(), "-", "")[:12], ext)
	dst := filepath.Join(dir, name)
	if err := os.Rename(tmpPath, dst); err != nil {
		return "", 0, err
	}
	cleanupTmp = false
	return dst, totalBytes, nil
}

// cacheRemoteViralVideoAsync downloads a parsed remote video (e.g. WeChat Channels signed CDN MP4)
// to the user's local disk in the background so it remains permanently playable offline (#571).
func (s *Server) cacheRemoteViralVideoAsync(rawURL, vaultItemID, radarPostID string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" || (vaultItemID == "" && radarPostID == "") {
		return false
	}
	dedupKey := vaultItemID + "|" + radarPostID
	if _, loaded := viralVideoCacheInFlight.LoadOrStore(dedupKey, true); loaded {
		return false
	}
	go func() {
		defer viralVideoCacheInFlight.Delete(dedupKey)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		dst, sizeBytes, err := downloadRemoteVideoToViral(ctx, u)
		if err != nil || dst == "" {
			return
		}
		used := false
		dir := appdir.ViralMedia()
		if vaultItemID != "" && s.DB != nil {
			if doc, gErr := s.DB.GetDoc(viralDocKind, vaultItemID); gErr == nil {
				if it, ok := decodeViralItem(doc); ok {
					oldVideo := strings.TrimSpace(it.VideoPath)
					it.VideoPath = dst
					it.ContentType = viral.ContentVideo
					if saved, sErr := s.saveViralItem(it); sErr == nil {
						used = true
						if oldVideo != "" && oldVideo != dst && isSubPathOf(dir, oldVideo) {
							_ = os.Remove(oldVideo)
						}
						s.Emit("viral", map[string]any{
							"action":    "video_cached",
							"id":        saved.ID,
							"videoPath": dst,
							"size":      sizeBytes,
						})
					}
				}
			}
		}
		if radarPostID != "" {
			if r := s.viralRadar(); r != nil {
				if _, rErr := r.SetPostLocalVideoPath(radarPostID, dst); rErr == nil {
					used = true
				}
			}
		}
		if !used {
			_ = os.Remove(dst)
		}
	}()
	return true
}

func detectViralVideoExt(head []byte, contentType string) (string, bool) {
	trimmed := bytes.TrimSpace(head)
	if len(trimmed) > 0 {
		lowHead := strings.ToLower(string(trimmed[:min(len(trimmed), 32)]))
		if strings.HasPrefix(lowHead, "<html") || strings.HasPrefix(lowHead, "<!doctype") ||
			strings.HasPrefix(lowHead, "<?xml") || strings.HasPrefix(lowHead, "{") || strings.HasPrefix(lowHead, "[") {
			return "", false
		}
	}
	// WebM / Matroska EBML header: 1A 45 DF A3
	if len(head) >= 4 && head[0] == 0x1A && head[1] == 0x45 && head[2] == 0xDF && head[3] == 0xA3 {
		return ".webm", true
	}
	// ISO BMFF / MP4 / fMP4 boxes (ftyp, moov, moof, mdat, styp, free, wide, sidx)
	if len(head) >= 8 {
		box := string(head[4:8])
		switch box {
		case "ftyp", "moov", "moof", "mdat", "styp", "free", "wide", "sidx":
			return ".mp4", true
		}
	}
	// Ogg container
	if len(head) >= 4 && string(head[:4]) == "OggS" {
		return ".ogv", true
	}
	lowCT := strings.ToLower(strings.TrimSpace(contentType))
	if strings.Contains(lowCT, "video/webm") {
		return ".webm", true
	}
	if strings.Contains(lowCT, "video/mp4") || strings.Contains(lowCT, "video/quicktime") {
		return ".mp4", true
	}
	return "", false
}

func (s *Server) viralClipVideo(w http.ResponseWriter, r *http.Request) (any, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxViralVideoBytes)
	defer r.Body.Close()

	head := make([]byte, 64)
	nHead, readErr := io.ReadFull(r.Body, head)
	if readErr != nil && readErr != io.ErrUnexpectedEOF && readErr != io.EOF {
		return nil, bad("读取视频数据失败：" + readErr.Error())
	}
	head = head[:nHead]
	if len(head) < 16 {
		return nil, bad("视频数据过小或为空")
	}
	ext, ok := detectViralVideoExt(head, r.Header.Get("Content-Type"))
	if !ok {
		return nil, bad("不支持的视频格式或非有效视频流")
	}

	dir := appdir.ViralMedia()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	tmpFile, err := os.CreateTemp(dir, "vid_upload_*.tmp")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		_ = tmpFile.Close()
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	writtenHead, err := tmpFile.Write(head)
	if err != nil {
		return nil, err
	}
	writtenRest, err := io.Copy(tmpFile, r.Body)
	if err != nil {
		return nil, bad("保存视频失败（可能超过 200MB 上限）：" + err.Error())
	}
	totalBytes := int64(writtenHead) + writtenRest
	if totalBytes < 1024 {
		return nil, bad("视频文件不完整，已忽略")
	}
	if err := tmpFile.Close(); err != nil {
		return nil, err
	}

	name := fmt.Sprintf("vid_%s%s", strings.ReplaceAll(uuid.NewString(), "-", "")[:12], ext)
	dst := filepath.Join(dir, name)
	if err := os.Rename(tmpPath, dst); err != nil {
		return nil, err
	}
	cleanupTmp = false

	itemID := strings.TrimSpace(r.URL.Query().Get("itemId"))
	if itemID != "" {
		doc, err := s.DB.GetDoc(viralDocKind, itemID)
		if err != nil {
			_ = os.Remove(dst)
			return nil, notFound("爆款条目不存在")
		}
		it, ok := decodeViralItem(doc)
		if !ok {
			_ = os.Remove(dst)
			return nil, bad("爆款数据损坏")
		}
		oldVideo := strings.TrimSpace(it.VideoPath)
		it.VideoPath = dst
		it.ContentType = viral.ContentVideo
		if dur, dErr := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("durationSec"))); dErr == nil && dur > 0 {
			it.Metrics.DurationSec = dur
		}
		saved, err := s.saveViralItem(it)
		if err != nil {
			_ = os.Remove(dst)
			return nil, err
		}
		if oldVideo != "" && oldVideo != dst && isSubPathOf(dir, oldVideo) {
			_ = os.Remove(oldVideo)
		}
		s.Emit("viral", map[string]any{"action": "saved", "id": saved.ID, "merged": true})
		return map[string]any{"ok": true, "videoPath": dst, "size": totalBytes, "item": saved}, nil
	}
	return map[string]any{"ok": true, "videoPath": dst, "size": totalBytes}, nil
}

func xClipNeedsFxEnrichment(req *viralUpsertReq) bool {
	if req == nil {
		return false
	}
	if _, _, ok := viral.ParseXStatusURL(req.SourceURL); !ok {
		return false
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || title == "X 爆款内容" || title == "X 推文灵感" {
		return true
	}
	if strings.TrimSpace(req.RawText) == "" ||
		strings.TrimSpace(req.AuthorName) == "" ||
		strings.TrimSpace(req.AuthorHandle) == "" ||
		strings.TrimSpace(req.CoverURL) == "" ||
		strings.TrimSpace(req.VideoURL) == "" ||
		strings.TrimSpace(req.PublishedAt) == "" ||
		len(req.RemoteImageURLs) == 0 {
		return true
	}
	if parseAnyMetricCount(req.Views) == 0 ||
		parseAnyMetricCount(req.Likes) == 0 ||
		parseAnyMetricCount(req.Shares) == 0 ||
		parseAnyMetricCount(req.Comments) == 0 ||
		parseAnyMetricCount(req.Collects) == 0 {
		return true
	}
	return false
}

// enrichXClipViaFxTwitter backfills missing X/Twitter fields from FxTwitter/VxTwitter
// when the browser DOM changes (e.g. x-web rewrite), without ever overwriting fields
// the extension already captured (such as reply-thread text or topComments) (#945).
func enrichXClipViaFxTwitter(ctx context.Context, req *viralUpsertReq) {
	if !xClipNeedsFxEnrichment(req) {
		return
	}
	eCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	opts := viral.XVideoOptions{
		FxAPIBase:  fxTwitterAPIBase,
		VxAPIBase:  vxTwitterAPIBase,
		DirectBase: "-",
	}
	meta, err := viral.ResolveXVideoMeta(eCtx, nil, req.SourceURL, opts)
	if err != nil {
		return
	}
	if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Title) == "X 爆款内容" || strings.TrimSpace(req.Title) == "X 推文灵感" {
		if t := strings.TrimSpace(meta.Title); t != "" {
			req.Title = t
		}
	}
	if strings.TrimSpace(req.RawText) == "" && strings.TrimSpace(meta.FullText) != "" {
		req.RawText = strings.TrimSpace(meta.FullText)
	}
	if strings.TrimSpace(req.Summary) == "" && strings.TrimSpace(meta.FullText) != "" {
		req.Summary = firstNRunes(strings.TrimSpace(meta.FullText), 260)
	}
	if strings.TrimSpace(req.AuthorName) == "" && strings.TrimSpace(meta.AuthorName) != "" {
		req.AuthorName = strings.TrimSpace(meta.AuthorName)
	}
	if strings.TrimSpace(req.AuthorHandle) == "" && strings.TrimSpace(meta.AuthorHandle) != "" {
		req.AuthorHandle = strings.TrimSpace(meta.AuthorHandle)
	}
	if strings.TrimSpace(req.PublishedAt) == "" && strings.TrimSpace(meta.PublishedAt) != "" {
		req.PublishedAt = strings.TrimSpace(meta.PublishedAt)
	}
	if strings.TrimSpace(req.VideoURL) == "" && strings.TrimSpace(meta.VideoURL) != "" {
		req.VideoURL = strings.TrimSpace(meta.VideoURL)
	}
	if req.DurationSec == 0 && meta.DurationSec > 0 {
		req.DurationSec = meta.DurationSec
	}
	if strings.TrimSpace(req.CoverURL) == "" {
		if strings.TrimSpace(meta.ThumbnailURL) != "" {
			req.CoverURL = strings.TrimSpace(meta.ThumbnailURL)
		} else if len(meta.MediaURLs) > 0 {
			req.CoverURL = strings.TrimSpace(meta.MediaURLs[0])
		}
	}
	if len(req.RemoteImageURLs) == 0 && len(meta.MediaURLs) > 0 {
		req.RemoteImageURLs = append([]string(nil), meta.MediaURLs...)
	}
	if meta.Metrics != nil {
		if parseAnyMetricCount(req.Views) == 0 && meta.Metrics.Views > 0 {
			req.Views = meta.Metrics.Views
		}
		if parseAnyMetricCount(req.Likes) == 0 && meta.Metrics.Likes > 0 {
			req.Likes = meta.Metrics.Likes
		}
		if parseAnyMetricCount(req.Shares) == 0 && meta.Metrics.Shares > 0 {
			req.Shares = meta.Metrics.Shares
		}
		if parseAnyMetricCount(req.Comments) == 0 && meta.Metrics.Comments > 0 {
			req.Comments = meta.Metrics.Comments
		}
		if parseAnyMetricCount(req.Collects) == 0 && meta.Metrics.Collects > 0 {
			req.Collects = meta.Metrics.Collects
		}
	}
}

func (s *Server) viralClip(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req viralUpsertReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	enrichXClipViaFxTwitter(r.Context(), &req)
	item, merged, err := s.upsertViralFromRequest(r.Context(), req, "clipper")
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "item": item, "merged": merged}, nil
}

func (s *Server) viralPatch(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	doc, err := s.DB.GetDoc(viralDocKind, id)
	if err != nil {
		return nil, notFound("爆款条目不存在")
	}
	it, ok := decodeViralItem(doc)
	if !ok {
		return nil, bad("爆款数据损坏")
	}
	var req struct {
		Title            *string               `json:"title"`
		Summary          *string               `json:"summary"`
		RawText          *string               `json:"rawText"`
		SourceURL        *string               `json:"sourceUrl"`
		AuthorName       *string               `json:"authorName"`
		Platform         *string               `json:"platform"`
		ContentType      *string               `json:"contentType"`
		Category         *string               `json:"category"`
		Folder           *string               `json:"folder"`
		Tags             *[]string             `json:"tags"`
		Notes            *string               `json:"notes"`
		Favorite         *bool                 `json:"favorite"`
		DigestStatus     *string               `json:"digestStatus"`
		ReuseSummary     *string               `json:"reuseSummary"`
		StructureTag     *string               `json:"structureTag"`
		AppendUsedInRef  *string               `json:"appendUsedInRef"`
		LastResurfacedAt *string               `json:"lastResurfacedAt"`
		Metrics          *viral.Metrics        `json:"metrics"`
		Analysis         *viral.Analysis       `json:"analysis"`
		TopComments      *[]viral.RadarComment `json:"topComments"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.DigestStatus != nil {
		ds := strings.ToLower(strings.TrimSpace(*req.DigestStatus))
		if ds == "" || ds == "evergreen" || ds == "reused" || ds == "archived" {
			it.DigestStatus = ds
		}
	}
	if req.ReuseSummary != nil {
		it.ReuseSummary = strings.TrimSpace(*req.ReuseSummary)
	}
	if req.StructureTag != nil {
		it.StructureTag = strings.TrimSpace(*req.StructureTag)
	}
	if req.AppendUsedInRef != nil {
		ref := strings.TrimSpace(*req.AppendUsedInRef)
		if ref != "" {
			exists := false
			for _, old := range it.UsedInRefs {
				if old == ref {
					exists = true
					break
				}
			}
			if !exists {
				it.UsedInRefs = append(it.UsedInRefs, ref)
			}
			if it.DigestStatus == "" || it.DigestStatus == "evergreen" {
				it.DigestStatus = "reused"
			}
		}
	}
	if req.LastResurfacedAt != nil {
		it.LastResurfacedAt = strings.TrimSpace(*req.LastResurfacedAt)
	}
	if req.Title != nil {
		it.Title = strings.TrimSpace(*req.Title)
	}
	if req.Summary != nil {
		it.Summary = strings.TrimSpace(*req.Summary)
	}
	if req.RawText != nil {
		it.RawText = strings.TrimSpace(*req.RawText)
	}
	if req.SourceURL != nil {
		it.SourceURL = viral.PreserveAccessURL(it.Platform, *req.SourceURL)
	}
	if req.AuthorName != nil {
		it.AuthorName = strings.TrimSpace(*req.AuthorName)
	}
	if req.Platform != nil {
		it.Platform = viral.NormalizePlatform(*req.Platform)
	}
	if req.ContentType != nil {
		it.ContentType = viral.InferContentType(it.Platform, *req.ContentType)
	}
	if req.Category != nil {
		it.Category = strings.TrimSpace(*req.Category)
	}
	if req.Folder != nil {
		it.Folder = strings.TrimSpace(*req.Folder)
	}
	if req.Tags != nil {
		it.Tags = viral.NormalizeTags(*req.Tags)
	}
	if req.Notes != nil {
		it.Notes = strings.TrimSpace(*req.Notes)
	}
	if req.Favorite != nil {
		it.Favorite = *req.Favorite
	}
	if req.Metrics != nil {
		it.Metrics = *req.Metrics
	}
	if req.Analysis != nil {
		it.Analysis = req.Analysis
	}
	if req.TopComments != nil {
		it.TopComments = sanitizeViralComments(*req.TopComments)
	}
	saved, err := s.saveViralItem(it)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "item": saved}, nil
}

func (s *Server) viralDelete(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少条目 ID")
	}
	var oldVideoPath string
	if doc, err := s.DB.GetDoc(viralDocKind, id); err == nil {
		if it, ok := decodeViralItem(doc); ok {
			oldVideoPath = strings.TrimSpace(it.VideoPath)
		}
	}
	if err := s.DB.DeleteDocHard(viralDocKind, id); err != nil {
		return nil, err
	}
	s.invalidateViralCache()
	if oldVideoPath != "" && isSubPathOf(appdir.ViralMedia(), oldVideoPath) {
		_ = os.Remove(oldVideoPath)
	}
	return map[string]any{"ok": true, "id": id}, nil
}

func (s *Server) viralOpenRemix(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	doc, err := s.DB.GetDoc(viralDocKind, id)
	if err != nil {
		return nil, notFound("爆款条目不存在")
	}
	it, ok := decodeViralItem(doc)
	if !ok {
		return nil, bad("爆款数据损坏")
	}
	var refs []string
	for _, p := range it.ImagePaths {
		if _, err := os.Stat(p); err == nil {
			refs = append(refs, p)
		}
	}
	if len(refs) == 0 && it.CoverPath != "" {
		if _, err := os.Stat(it.CoverPath); err == nil {
			refs = append(refs, it.CoverPath)
		}
	}
	if len(refs) == 0 {
		// Best-effort cache remote cover/image URLs for cloud/radar viral items (#914).
		var remoteURLs []string
		seenURL := map[string]bool{}
		isEcom := func(p, src string) bool {
			switch strings.ToLower(strings.TrimSpace(p)) {
			case "amazon", "taobao", "tmall":
				return true
			case "", "web", "other":
				return viral.DetectEcommercePlatform(src) != ""
			default:
				return false
			}
		}(it.Platform, it.SourceURL)
		addRemote := func(raw string) {
			u := viral.NormalizeEcommerceImageURL(strings.TrimSpace(raw))
			if u == "" || seenURL[u] || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) {
				return
			}
			if !isEcom && viral.DetectEcommercePlatform(u) != "" {
				isEcom = true
			}
			seenURL[u] = true
			remoteURLs = append(remoteURLs, u)
		}
		addRemote(it.CoverURL)
		if it.Extra != nil {
			for _, key := range []string{"imageUrls", "images"} {
				if arr, ok := it.Extra[key].([]any); ok {
					for _, elem := range arr {
						addRemote(asString(elem))
					}
				}
			}
		}
		maxRemote := 4
		dlTimeout := 8 * time.Second
		if isEcom {
			maxRemote = 20
			dlTimeout = 20 * time.Second
		}
		if len(remoteURLs) > maxRemote {
			remoteURLs = remoteURLs[:maxRemote]
		}
		if len(remoteURLs) > 0 {
			dlCtx, cancel := context.WithTimeout(r.Context(), dlTimeout)
			for _, u := range remoteURLs {
				if p := downloadCoverToViral(dlCtx, u); p != "" {
					refs = append(refs, p)
				}
			}
			cancel()
		}
	}
	var videoPath string
	if vp := strings.TrimSpace(it.VideoPath); vp != "" {
		if _, err := os.Stat(vp); err == nil {
			videoPath = vp
		}
	}
	noteText := strings.TrimSpace(firstStr(it.RawText, it.Summary))
	hasTranscript := false
	if it.Transcript != nil {
		var trParts []string
		if hook := strings.TrimSpace(it.Transcript.Hook); hook != "" {
			trParts = append(trParts, "开场钩子："+hook)
		}
		if script := strings.TrimSpace(firstStr(it.Transcript.CleanScript, it.Transcript.RawText)); script != "" {
			trParts = append(trParts, script)
		}
		if len(it.Transcript.KeyPoints) > 0 {
			var pts []string
			for _, kp := range it.Transcript.KeyPoints {
				if s := strings.TrimSpace(kp); s != "" {
					pts = append(pts, "- "+s)
				}
			}
			if len(pts) > 0 {
				trParts = append(trParts, "核心要点：\n"+strings.Join(pts, "\n"))
			}
		}
		if len(trParts) > 0 {
			hasTranscript = true
			trBlock := strings.Join(trParts, "\n")
			if noteText == "" {
				noteText = "【视频口播稿】\n" + trBlock
			} else if !strings.Contains(noteText, trBlock) {
				noteText = noteText + "\n\n【视频口播稿】\n" + trBlock
			}
		}
	}
	note := map[string]any{
		"refs":          refs,
		"strength":      65,
		"title":         it.Title,
		"text":          noteText,
		"hasTranscript": hasTranscript,
		"tags":          it.Tags,
		"sourceUrl":     it.SourceURL,
		"authorName":    it.AuthorName,
		"authorHandle":  it.AuthorHandle,
		"metrics":       it.Metrics,
		"viralId":       it.ID,
		"platform":      it.Platform,
		"contentType":   it.ContentType,
		"videoPath":     videoPath,
		"videoUrl":      strings.TrimSpace(it.VideoURL),
		"total":         len(refs),
	}
	s.remix.Lock()
	s.remix.note = note
	s.remix.Unlock()
	s.trackViralFeature("viral_convert", map[string]any{"target": "remix", "platform": it.Platform})
	return map[string]any{"ok": true, "count": len(refs), "note": note}, nil
}

func (s *Server) viralTrackConvert(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Target   string `json:"target"` // article | studio | remix
		Platform string `json:"platform"`
	}
	_ = decode(r, &req)
	target := strings.ToLower(strings.TrimSpace(req.Target))
	switch target {
	case "article", "studio", "remix":
	default:
		return map[string]any{"ok": true}, nil
	}
	s.trackViralFeature("viral_convert", map[string]any{
		"target":   target,
		"platform": viral.NormalizePlatform(req.Platform),
	})
	return map[string]any{"ok": true}, nil
}

// ---------- Batch One-Click Translation to Chinese (with in-memory cache) ----------

type viralTranslationEntry struct {
	TitleZh   string `json:"titleZh"`
	SummaryZh string `json:"summaryZh"`
}

var (
	viralTransMu    sync.RWMutex
	viralTransCache = map[string]viralTranslationEntry{}
)

func viralTransCacheKey(title, summary string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(title) + "\n---\n" + strings.TrimSpace(summary)))
	return hex.EncodeToString(sum[:16])
}

var (
	reMarkdownImageStrip = regexp.MustCompile(`!\[[^\]]*\]\([^)]+\)`)
	reMarkdownLinkStrip  = regexp.MustCompile(`\[([^\]]*)\]\([^)]+\)`)
	reBareURLStrip       = regexp.MustCompile(`(?i)https?://\S+`)
)

func viralMediaFileAlive(p string) bool {
	clean := strings.TrimSpace(p)
	if clean == "" {
		return false
	}
	st, err := os.Stat(clean)
	return err == nil && !st.IsDir() && st.Size() > 0
}

func mostlyChinese(s string) bool {
	cleaned := reMarkdownImageStrip.ReplaceAllString(s, " ")
	cleaned = reMarkdownLinkStrip.ReplaceAllString(cleaned, "$1")
	cleaned = reBareURLStrip.ReplaceAllString(cleaned, " ")
	var han, latin int
	for _, r := range cleaned {
		switch {
		case r >= 0x4E00 && r <= 0x9FFF:
			han++
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			latin++
		}
	}
	if latin == 0 {
		return true
	}
	return han > 0 && han*2 >= latin
}

func (s *Server) viralTranslate(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ModelRef string `json:"modelRef"`
		Brief    string `json:"brief"`
		Items    []struct {
			Key     string `json:"key"`
			Title   string `json:"title"`
			Summary string `json:"summary"`
		} `json:"items"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Items) == 0 && strings.TrimSpace(req.Brief) == "" {
		return nil, bad("没有需要翻译的内容")
	}

	out := map[string]viralTranslationEntry{}
	type pendingItem struct {
		Key      string `json:"key"`
		CacheKey string `json:"-"`
		Title    string `json:"title"`
		Summary  string `json:"summary,omitempty"`
	}
	var todo []pendingItem
	for _, it := range req.Items {
		if len(todo) >= 40 {
			break
		}
		k := strings.TrimSpace(it.Key)
		t := strings.TrimSpace(it.Title)
		sm := firstNRunes(strings.TrimSpace(it.Summary), 260)
		if k == "" || (t == "" && sm == "") {
			continue
		}
		if mostlyChinese(t + " " + sm) {
			out[k] = viralTranslationEntry{TitleZh: t, SummaryZh: sm}
			continue
		}
		ck := viralTransCacheKey(t, sm)
		viralTransMu.RLock()
		cached, hit := viralTransCache[ck]
		viralTransMu.RUnlock()
		if hit {
			out[k] = cached
			continue
		}
		todo = append(todo, pendingItem{Key: k, CacheKey: ck, Title: t, Summary: sm})
	}

	// Translate items in batches of 15 to keep latency fast and JSON rock-solid.
	const batchSize = 15
	for start := 0; start < len(todo); start += batchSize {
		end := min(start+batchSize, len(todo))
		chunk := todo[start:end]
		inJSON, _ := json.Marshal(chunk)
		promptText := fmt.Sprintf(`你是一位精通科技、AI 与自媒体选题的专业翻译编辑。请将以下 JSON 数组中每条内容的 title 和 summary 翻译为自然、地道、信息密度高的简体中文（专有名词、项目名如 GitHub 仓库 owner/repo、模型名如 Claude / GPT 可保留英文并在括号或后文自然衔接）。
严格输出一个 JSON 对象（不要输出 Markdown 代码块）：
{"items": [{"key": "原key", "titleZh": "中文标题", "summaryZh": "中文摘要"}]}

待翻译列表：
%s`, string(inJSON))

		rawOut, _, err := s.runRemixLLM(r.Context(), "text", req.ModelRef, promptText, nil, nil, 2400, "viral_translate")
		if err != nil {
			return nil, bad("翻译失败：" + err.Error())
		}
		var parsed struct {
			Items []struct {
				Key       string `json:"key"`
				TitleZh   string `json:"titleZh"`
				SummaryZh string `json:"summaryZh"`
			} `json:"items"`
		}
		if err := unmarshalLooseJSON(rawOut, &parsed); err != nil {
			return nil, bad("解析翻译结果失败，请切换模型重试")
		}
		byKey := map[string]pendingItem{}
		for _, p := range chunk {
			byKey[p.Key] = p
		}
		viralTransMu.Lock()
		if len(viralTransCache) > 2000 {
			viralTransCache = map[string]viralTranslationEntry{}
		}
		for _, tr := range parsed.Items {
			orig, ok := byKey[tr.Key]
			if !ok {
				continue
			}
			entry := viralTranslationEntry{
				TitleZh:   firstStr(strings.TrimSpace(tr.TitleZh), orig.Title),
				SummaryZh: firstStr(strings.TrimSpace(tr.SummaryZh), orig.Summary),
			}
			out[tr.Key] = entry
			viralTransCache[orig.CacheKey] = entry
		}
		viralTransMu.Unlock()
	}

	briefZh := ""
	if b := strings.TrimSpace(req.Brief); b != "" {
		if mostlyChinese(b) {
			briefZh = b
		} else {
			promptText := fmt.Sprintf(`请将以下 Markdown 简报翻译为自然流畅的简体中文，保留原有 Markdown 标题和列表格式，严格输出 JSON：{"briefZh": "中文Markdown"}\n\n%s`, firstNRunes(b, 4000))
			if rawOut, _, err := s.runRemixLLM(r.Context(), "text", req.ModelRef, promptText, nil, nil, 2200, "viral_translate"); err == nil {
				var pb struct {
					BriefZh string `json:"briefZh"`
				}
				if unmarshalLooseJSON(rawOut, &pb) == nil && strings.TrimSpace(pb.BriefZh) != "" {
					briefZh = strings.TrimSpace(pb.BriefZh)
				}
			}
		}
	}

	s.trackViralFeature("viral_translate", map[string]any{"count": len(todo)})
	return map[string]any{
		"ok":           true,
		"translations": out,
		"briefZh":      briefZh,
		"translated":   len(todo),
	}, nil
}

// ---------- Screenshot Vision Import (WeChat Channels / WeChat Article Metrics) ----------

func (s *Server) viralImportScreenshot(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ImageDataURL string `json:"imageDataUrl"`
		PlatformHint string `json:"platformHint"`
		PastedText   string `json:"pastedText"`
		SourceURL    string `json:"sourceUrl"`
		ModelRef     string `json:"modelRef"`
		AutoSave     bool   `json:"autoSave"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.ImageDataURL) == "" {
		return nil, bad("请先粘贴或上传截图")
	}
	savedPath, err := persistViralDataURL(req.ImageDataURL, "shot")
	if err != nil {
		return nil, err
	}

	promptText := fmt.Sprintf(`你是一位自媒体数据整理助手。请仔细读取这张社媒页面截图（可能来自微信视频号、微信公众号文章/贴图、小红书、抖音、X 或 YouTube），提取公开展示的元数据与互动数字，并严格输出一个 JSON 对象（不要输出 Markdown 代码块）：
{
  "platform": "wechat_channels | wechat_article | wechat_gallery | xiaohongshu | douyin | x_article | youtube | other",
  "contentType": "video | article | gallery | note",
  "title": "内容标题或视频主文案（精炼准确）",
  "summary": "简介或正文核心要点（120字以内）",
  "authorName": "博主/公众号名称",
  "views": 0,
  "likes": 0,
  "collects": 0,
  "comments": 0,
  "shares": 0,
  "tags": ["标签1", "标签2"],
  "category": "AI工具 | 自媒体运营 | 商业财经 | 知识科普 | 生活方式 | 电商带货 | 其他"
}
规则：
1. 互动数字请统一换算为纯整数（例如 "1.2万" -> 12000，"10万+" -> 100000；截图中未显示的数字填 0，绝不编造）。
2. 微信视频号常见底部图标：爱心/大拇指=likes，转发箭头=shares，收藏星标=collects，气泡=comments；公众号底部"阅读"=views，"点赞"=likes，"在看/推荐"=collects，"转发/分享"=shares。
3. 用户提示平台：%s；用户粘贴补充文案：%s`,
		firstStr(req.PlatformHint, "自动识别"),
		firstNRunes(strings.TrimSpace(req.PastedText), 600),
	)

	rawText, _, err := s.runRemixLLM(r.Context(), "vision", req.ModelRef, promptText, []string{req.ImageDataURL}, []string{savedPath}, 1200, "viral_screenshot")
	if err != nil {
		return nil, bad("视觉识别失败：" + err.Error())
	}
	var parsed struct {
		Platform    string   `json:"platform"`
		ContentType string   `json:"contentType"`
		Title       string   `json:"title"`
		Summary     string   `json:"summary"`
		AuthorName  string   `json:"authorName"`
		Views       any      `json:"views"`
		Likes       any      `json:"likes"`
		Collects    any      `json:"collects"`
		Comments    any      `json:"comments"`
		Shares      any      `json:"shares"`
		Tags        []string `json:"tags"`
		Category    string   `json:"category"`
	}
	if err := unmarshalLooseJSON(rawText, &parsed); err != nil {
		return nil, bad("解析识别结果失败，请重试或手动填写")
	}

	plat := viral.NormalizePlatform(firstStr(req.PlatformHint, parsed.Platform))
	if plat == "" || plat == viral.PlatformOther {
		plat = viral.PlatformWechatChannels
	}
	extracted := viralUpsertReq{
		Platform:        plat,
		ContentType:     viral.InferContentType(plat, parsed.ContentType),
		Title:           firstStr(strings.TrimSpace(parsed.Title), firstNRunes(req.PastedText, 60), "截图导入爆款"),
		Summary:         strings.TrimSpace(parsed.Summary),
		RawText:         strings.TrimSpace(req.PastedText),
		SourceURL:       strings.TrimSpace(req.SourceURL),
		AuthorName:      strings.TrimSpace(parsed.AuthorName),
		LocalImagePaths: []string{savedPath},
		Category:        strings.TrimSpace(parsed.Category),
		Tags:            viral.NormalizeTags(parsed.Tags),
		IngestMode:      "screenshot",
		Metrics: &viral.Metrics{
			Views:        parseAnyMetricCount(parsed.Views),
			Likes:        parseAnyMetricCount(parsed.Likes),
			Collects:     parseAnyMetricCount(parsed.Collects),
			Comments:     parseAnyMetricCount(parsed.Comments),
			Shares:       parseAnyMetricCount(parsed.Shares),
			MetricSource: "screenshot_ocr",
		},
	}

	if req.AutoSave {
		item, merged, err := s.upsertViralFromRequest(r.Context(), extracted, "screenshot")
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "saved": true, "merged": merged, "item": item, "extracted": extracted, "coverPath": savedPath}, nil
	}
	return map[string]any{"ok": true, "saved": false, "extracted": extracted, "coverPath": savedPath}, nil
}

// ---------- AI Viral Gene Breakdown ----------

func (s *Server) viralAnalyze(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	doc, err := s.DB.GetDoc(viralDocKind, id)
	if err != nil {
		return nil, notFound("爆款条目不存在")
	}
	it, ok := decodeViralItem(doc)
	if !ok {
		return nil, bad("爆款数据损坏")
	}
	var req struct {
		ModelRef string   `json:"modelRef"`
		SkillIDs []string `json:"skillIds,omitempty"`
	}
	_ = decode(r, &req)

	var commentsContext strings.Builder
	if len(it.TopComments) > 0 {
		commentsContext.WriteString("\n- 读者热门评论参考：")
		for i, cm := range it.TopComments {
			if i >= 12 {
				break
			}
			author := firstStr(strings.TrimSpace(cm.Author), "网友")
			commentsContext.WriteString(fmt.Sprintf("\n  %d) %s", i+1, author))
			if cm.Likes > 0 {
				commentsContext.WriteString(fmt.Sprintf("（♥%d）", cm.Likes))
			}
			commentsContext.WriteString("：" + firstNRunes(cm.Content, 180))
		}
	}

	commentSchema := ""
	if len(it.TopComments) > 0 {
		commentSchema = `,
  "commentInsights": {
    "questions": ["高频提问（观众没看懂什么，严格依据评论原文提炼，最多4条，无则留空数组）"],
    "complaints": ["吐槽抱怨（真实情绪与痛点，最多4条，无则留空数组）"],
    "toolRequests": ["求推荐/求模板/求链接（强需求/变现信号，最多4条，无则留空数组）"],
    "moreRequests": ["催更/想要更多（适合做续集或系列化的需求，最多4条，无则留空数组）"],
    "angles": ["基于以上评论区未满足需求提炼的3-4个差异化二创选题切角（每条一句话，可直接拿来做选题）"]
  }`
	}

	promptText := fmt.Sprintf(`你是一位资深的跨平台爆款内容拆解编辑。请拆解以下爆款素材的传播基因，并严格输出一个 JSON 对象（不要输出 Markdown 代码块）：
{
  "hookFormula": "一句话提炼标题/前3秒钩子公式（可套用模板）",
  "whyItWorked": "100-180字讲透它为什么能引发高互动/收藏/转发（切中什么痛点、反差或情绪价值，可结合评论区读者反馈）",
  "structure": ["第1步：开头钩子...", "第2步：核心干货/反转...", "第3步：收尾互动..."],
  "visualStyleNotes": "封面/配图的构图、配色、大字排版与视觉抓手建议",
  "recommendedStyles": ["推荐适合手绘风复刻的视觉风格关键词或画风编号，2-3个"],
  "titleTemplates": ["可直接套用到其他选题的3个爆款标题公式"]%s
}

素材信息：
- 平台：%s（形态：%s）
- 标题：%s
- 作者：%s
- 互动数据：浏览 %d / 点赞 %d / 收藏 %d / 评论 %d / 转发 %d
- 简介与正文：%s%s`,
		commentSchema,
		it.Platform, it.ContentType, it.Title, it.AuthorName,
		it.Metrics.Views, it.Metrics.Likes, it.Metrics.Collects, it.Metrics.Comments, it.Metrics.Shares,
		firstNRunes(firstStr(it.RawText, it.Summary), 2500),
		commentsContext.String(),
	)

	var imageURLs, imagePaths []string
	capability := "text"
	if it.CoverPath != "" {
		if raw, err := os.ReadFile(it.CoverPath); err == nil && len(raw) > 0 && len(raw) <= 4<<20 {
			mime := http.DetectContentType(raw)
			if strings.HasPrefix(mime, "image/") {
				imageURLs = []string{"data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)}
				imagePaths = []string{it.CoverPath}
				capability = "vision"
			}
		}
	}

	rawOut, _, err := s.runRemixLLMWithSkills(r.Context(), capability, req.ModelRef, "", promptText, imageURLs, imagePaths, 1800, "viral_analyze", req.SkillIDs)
	if err != nil && capability == "vision" {
		// Graceful fallback to text-only if user only has a text model configured.
		rawOut, _, err = s.runRemixLLMWithSkills(r.Context(), "text", req.ModelRef, "", promptText, nil, nil, 1800, "viral_analyze", req.SkillIDs)
	}
	if err != nil {
		return nil, bad("AI 拆解失败：" + err.Error())
	}

	var parsed viral.Analysis
	if err := unmarshalLooseJSON(rawOut, &parsed); err != nil {
		return nil, bad("解析 AI 拆解结果失败，请重试")
	}
	if it.Analysis != nil && it.Analysis.CuratorNote != "" && parsed.CuratorNote == "" {
		parsed.CuratorNote = it.Analysis.CuratorNote
	}
	if it.Analysis != nil && len(it.Analysis.RemixPages) > 0 && len(parsed.RemixPages) == 0 {
		parsed.RemixPages = it.Analysis.RemixPages
	}
	if it.Analysis != nil && it.Analysis.CommentInsights != nil && parsed.CommentInsights == nil && len(it.TopComments) == 0 {
		parsed.CommentInsights = it.Analysis.CommentInsights
	}
	parsed.AnalyzedAt = time.Now().UTC().Format(time.RFC3339)
	parsed.Model = firstStr(req.ModelRef, "auto")
	it.Analysis = &parsed

	saved, err := s.saveViralItem(it)
	if err != nil {
		return nil, err
	}
	s.trackViralFeature("viral_ai_analyze", map[string]any{"platform": saved.Platform})
	return map[string]any{"ok": true, "item": saved}, nil
}

// ---------- Direct URL Resolve (WeChat Channels share link / WeChat Official Account article) ----------

func (s *Server) viralResolveURL(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		URL string `json:"url"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(req.URL)
	if urls := viral.ExtractProfileURLs(raw); len(urls) > 0 {
		raw = urls[0]
	}
	if raw == "" {
		return nil, bad("请先粘贴有效的视频号或公众号链接")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, bad("无法解析链接格式")
	}
	host := strings.ToLower(u.Hostname())
	directTr := netutil.NewTransport()
	directTr.Proxy = nil
	directHC := &http.Client{Timeout: 18 * time.Second, Transport: directTr}

	if host == "channels.weixin.qq.com" || (host == "weixin.qq.com" && strings.HasPrefix(strings.ToLower(u.Path), "/sph/")) {
		feed, err := viral.ResolveWechatChannelsURL(r.Context(), directHC, raw)
		if err != nil {
			return nil, bad(err.Error())
		}
		return map[string]any{
			"ok":           true,
			"platform":     viral.PlatformWechatChannels,
			"contentType":  viral.ContentVideo,
			"title":        feed.Title,
			"summary":      feed.Summary,
			"authorName":   feed.AuthorName,
			"authorAvatar": feed.AuthorAvatar,
			"coverUrl":     feed.CoverURL,
			"sourceUrl":    feed.SourceURL,
			"publishedAt":  feed.PublishedAt,
			"metrics":      feed.Metrics,
		}, nil
	}

	if host == "mp.weixin.qq.com" {
		ext, err := (wechatMPAdapter{}).Extract(r.Context(), raw, u)
		if err != nil {
			return nil, err
		}
		cover := ""
		if len(ext.Images) > 0 {
			cover = ext.Images[0]
		}
		return map[string]any{
			"ok":          true,
			"platform":    viral.PlatformWechatArticle,
			"contentType": viral.ContentArticle,
			"title":       ext.Title,
			"summary":     firstNRunes(strings.TrimSpace(ext.Text), 320),
			"rawText":     ext.Text,
			"authorName":  ext.Author,
			"coverUrl":    cover,
			"sourceUrl":   viral.CanonicalizeURL(firstStr(ext.SourceURL, raw)),
			"metrics":     viral.Metrics{MetricSource: "api"},
		}, nil
	}

	return nil, bad("当前快速解析仅支持微信视频号（weixin.qq.com/sph/...）和微信公众号文章（mp.weixin.qq.com/s/...）链接")
}

func unmarshalLooseJSON(raw string, dst any) error {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	if err := json.Unmarshal([]byte(s), dst); err == nil {
		return nil
	}
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return json.Unmarshal([]byte(s[start:end+1]), dst)
	}
	return fmt.Errorf("未找到有效 JSON 对象")
}

// isAllowedShareMediaPath verifies p is an existing regular file inside the user's
// configured Handraw data, works, canvas, or library directories.
func isAllowedShareMediaPath(p string) (string, bool) {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || !filepath.IsAbs(clean) {
		return "", false
	}
	st := settings.Get()
	roots := []string{appdir.Root(), st.WorksDir, st.CanvasProjectDir}
	roots = append(roots, st.CanvasProjectDirs...)
	roots = append(roots, st.LegacyWorksDirs...)
	within := false
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if _, ok := pathWithinRoot(filepath.Clean(r), clean); ok {
			within = true
			break
		}
	}
	if !within {
		return "", false
	}
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() {
		return "", false
	}
	return clean, true
}

func unwrapShareMediaRef(rawPath, rawURL string) (localPath, remoteURL string) {
	localPath = strings.TrimSpace(rawPath)
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return localPath, ""
	}
	if strings.HasPrefix(s, "/files/local?") || strings.Contains(s, "/files/local?") {
		if u, err := url.Parse(s); err == nil {
			if p := strings.TrimSpace(u.Query().Get("p")); p != "" && localPath == "" {
				localPath = p
			}
		}
		return localPath, ""
	}
	if strings.HasPrefix(s, "/api/viral/cover?") || strings.Contains(s, "/api/viral/cover?") ||
		strings.HasPrefix(s, "/api/viral/video?") || strings.Contains(s, "/api/viral/video?") {
		if u, err := url.Parse(s); err == nil {
			if target := strings.TrimSpace(u.Query().Get("u")); target != "" {
				s = target
			}
		}
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return localPath, s
	}
	if filepath.IsAbs(s) && localPath == "" {
		localPath = s
	}
	return localPath, ""
}

func ensureCachedShareImage(ctx context.Context, rawURL, titleHint string) (string, error) {
	sum := sha256.Sum256([]byte(rawURL))
	key := hex.EncodeToString(sum[:12])
	shareDir := filepath.Join(appdir.Cache(), "share-media")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		return "", err
	}

	// Fast hit in viral-covers proxy cache first.
	coverKey := hex.EncodeToString(sum[:16])
	coverCacheFile := filepath.Join(appdir.Cache(), "viral-covers", coverKey+".img")
	var raw []byte
	if b, err := os.ReadFile(coverCacheFile); err == nil && len(b) > 0 {
		raw = b
	} else {
		fetched, _, fErr := fetchViralCoverBytes(ctx, rawURL)
		if fErr != nil {
			return "", bad("下载图片失败：" + fErr.Error())
		}
		raw = fetched
	}
	ext := sniffImageExt(raw)
	if ext == "" {
		ext = ".jpg"
	}
	prefix := sanitizeName(firstNRunes(strings.TrimSpace(titleHint), 28))
	if prefix == "" || prefix == "untitled" {
		prefix = "handraw"
	}
	dst := filepath.Join(shareDir, fmt.Sprintf("%s_%s%s", prefix, key[:8], ext))
	if info, err := os.Stat(dst); err == nil && !info.IsDir() && info.Size() == int64(len(raw)) {
		return dst, nil
	}
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		return "", err
	}
	return dst, nil
}

func resolveShareableMediaLocalPath(ctx context.Context, rawPath, rawURL, kind, titleHint string) (localPath, resolvedKind string, err error) {
	resolvedKind = strings.ToLower(strings.TrimSpace(kind))
	if resolvedKind != "video" {
		resolvedKind = "image"
	}
	candPath, remoteURL := unwrapShareMediaRef(rawPath, rawURL)
	if candPath != "" {
		if safe, ok := isAllowedShareMediaPath(candPath); ok {
			ext := strings.ToLower(filepath.Ext(safe))
			if ext == ".mp4" || ext == ".mov" || ext == ".webm" || ext == ".m4v" {
				resolvedKind = "video"
			}
			return safe, resolvedKind, nil
		}
		if remoteURL == "" {
			return "", resolvedKind, bad("媒体文件不存在或不在允许访问的目录内")
		}
	}
	if remoteURL == "" {
		return "", resolvedKind, bad("当前条目的媒体尚未下载到本地")
	}
	if resolvedKind == "video" {
		dst, _, dlErr := downloadRemoteVideoToViral(ctx, remoteURL)
		if dlErr != nil {
			return "", resolvedKind, bad("下载视频失败：" + dlErr.Error())
		}
		return dst, "video", nil
	}
	dst, imgErr := ensureCachedShareImage(ctx, remoteURL, titleHint)
	if imgErr != nil {
		return "", resolvedKind, imgErr
	}
	return dst, "image", nil
}

type viralShareMediaReq struct {
	Path  string `json:"path"`
	URL   string `json:"url"`
	Kind  string `json:"kind"` // image | video
	Title string `json:"title"`
}

func (s *Server) viralPrepareMedia(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req viralShareMediaReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	localPath, kind, err := resolveShareableMediaLocalPath(ctx, req.Path, req.URL, req.Kind, req.Title)
	if err != nil {
		return nil, err
	}
	info, _ := os.Stat(localPath)
	size := int64(0)
	if info != nil {
		size = info.Size()
	}
	ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(localPath)))
	if ct == "" {
		if kind == "video" {
			ct = "video/mp4"
		} else {
			ct = "image/jpeg"
		}
	}
	return map[string]any{
		"ok":       true,
		"path":     localPath,
		"filename": filepath.Base(localPath),
		"kind":     kind,
		"mime":     ct,
		"size":     size,
	}, nil
}

func (s *Server) viralCopyMedia(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req viralShareMediaReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	localPath, kind, err := resolveShareableMediaLocalPath(ctx, req.Path, req.URL, req.Kind, req.Title)
	if err != nil {
		return nil, err
	}
	if s.Host == nil {
		return nil, bad("当前未连接到桌面窗口，无法写入系统剪贴板")
	}
	if kind == "video" {
		if err := s.Host.CopyFile(localPath); err != nil {
			return nil, err
		}
	} else {
		if err := s.Host.CopyImage(localPath); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"ok":       true,
		"path":     localPath,
		"filename": filepath.Base(localPath),
		"kind":     kind,
	}, nil
}

func (s *Server) viralDragMedia(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req viralShareMediaReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	localPath, kind, err := resolveShareableMediaLocalPath(ctx, req.Path, req.URL, req.Kind, req.Title)
	if err != nil {
		return nil, err
	}
	if s.Host == nil {
		return map[string]any{"ok": false, "unsupported": true, "path": localPath, "kind": kind}, nil
	}
	dropped, err := s.Host.StartFileDrag(localPath)
	if err != nil {
		return map[string]any{
			"ok":          false,
			"unsupported": true,
			"error":       err.Error(),
			"path":        localPath,
			"kind":        kind,
		}, nil
	}
	return map[string]any{
		"ok":       true,
		"dropped":  dropped,
		"path":     localPath,
		"filename": filepath.Base(localPath),
		"kind":     kind,
	}, nil
}

func (s *Server) viralMediaDownload(w http.ResponseWriter, r *http.Request) {
	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	rawURL := strings.TrimSpace(r.URL.Query().Get("u"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	nameHint := strings.TrimSpace(r.URL.Query().Get("name"))
	localPath, resolvedKind, err := resolveShareableMediaLocalPath(r.Context(), rawPath, rawURL, kind, nameHint)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	dlName := filepath.Base(localPath)
	if clean := sanitizeName(firstNRunes(nameHint, 36)); clean != "" && clean != "untitled" {
		ext := filepath.Ext(localPath)
		if ext != "" && !strings.HasSuffix(strings.ToLower(clean), strings.ToLower(ext)) {
			dlName = clean + ext
		} else {
			dlName = clean
		}
	}
	ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(localPath)))
	if ct == "" {
		if resolvedKind == "video" {
			ct = "video/mp4"
		} else {
			ct = "application/octet-stream"
		}
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": dlName}))
	http.ServeFile(w, r, localPath)
}
