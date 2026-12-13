package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
	_ "golang.org/x/image/webp"
)

const (
	viralDocKind       = "viral"
	viralMarketsKVKey  = "viral_source_markets"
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

func viralSecretKey(sourceID, fieldKey string) string {
	return "viral-source:" + sourceID + ":" + fieldKey
}

func (s *Server) viralSourcesDir() string {
	return appdir.ViralSources()
}

func (s *Server) viralRegistry() *viral.Registry {
	if s.ViralSources == nil {
		s.ViralSources = viral.NewRegistry()
	}
	return s.ViralSources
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
	return it, true
}

func (s *Server) loadAllViralItems() []viral.Item {
	if s.DB == nil {
		return nil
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
	it.SourceURL = viral.CanonicalizeURL(it.SourceURL)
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
	case h == "qpic.cn" || strings.HasSuffix(h, ".qpic.cn") || strings.HasSuffix(h, ".weixin.qq.com"):
		return "https://mp.weixin.qq.com/", true
	case strings.HasSuffix(h, ".douyinpic.com") || strings.HasSuffix(h, ".byteimg.com") || strings.HasSuffix(h, ".snssdk.com") || strings.HasSuffix(h, ".bytedance.com"):
		return "https://www.douyin.com/", true
	case h == "xhscdn.com" || strings.HasSuffix(h, ".xhscdn.com") || strings.HasSuffix(h, ".xiaohongshu.com"):
		return "https://www.xiaohongshu.com/", true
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
	case h == "ytimg.com" || strings.HasSuffix(h, ".ytimg.com"):
		return "https://www.youtube.com/", false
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
	if ips, err := net.LookupIP(host); err == nil {
		for _, ip := range ips {
			if isPrivateOrLocalIP(ip) {
				return nil, false
			}
		}
	}
	return u, true
}

func fetchViralCoverBytes(ctx context.Context, rawURL string) ([]byte, string, error) {
	u, ok := isSafePublicCoverURL(rawURL)
	if !ok {
		return nil, "", bad("不允许代理该封面地址")
	}
	// Upgrade known HTTP-only return URLs (such as Bilibili http://i1.hdslb.com) to HTTPS.
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "http" && (strings.HasSuffix(host, ".hdslb.com") || strings.HasSuffix(host, ".zhimg.com") || strings.HasSuffix(host, ".qpic.cn")) {
		u.Scheme = "https"
	}
	referer, preferDirect := refererForViralCover(host)
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var hc *http.Client
	if preferDirect {
		tr := netutil.NewTransport()
		tr.Proxy = nil
		hc = &http.Client{Timeout: 10 * time.Second, Transport: tr}
	} else {
		hc = netutil.NewClient(10 * time.Second)
	}
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxViralImageBytes))
	if err != nil || len(raw) == 0 {
		return nil, "", fmt.Errorf("读取封面失败")
	}
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if !strings.HasPrefix(ct, "image/") {
		detected := http.DetectContentType(raw)
		if !strings.HasPrefix(detected, "image/") {
			return nil, "", bad("远程地址返回的不是有效图片")
		}
		ct = detected
	}
	return raw, ct, nil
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

// viralCoverProxy serves remote social-platform cover thumbnails with proper
// anti-hotlink Referer headers and local disk caching under cache/viral-covers.
func (s *Server) viralCoverProxy(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("u"))
	if rawURL == "" {
		http.Error(w, "missing u", http.StatusBadRequest)
		return
	}
	sum := sha256.Sum256([]byte(rawURL))
	key := hex.EncodeToString(sum[:16])
	cacheDir := filepath.Join(appdir.Cache(), "viral-covers")
	cacheFile := filepath.Join(cacheDir, key+".img")
	metaFile := filepath.Join(cacheDir, key+".ct")

	if data, err := os.ReadFile(cacheFile); err == nil && len(data) > 0 {
		ct := "image/jpeg"
		if b, e := os.ReadFile(metaFile); e == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "image/") {
			ct = strings.TrimSpace(string(b))
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(data)
		return
	}

	raw, ct, err := fetchViralCoverBytes(r.Context(), rawURL)
	if err != nil {
		http.Error(w, "cover unavailable", http.StatusBadGateway)
		return
	}
	if os.MkdirAll(cacheDir, 0o755) == nil {
		_ = os.WriteFile(cacheFile, raw, 0o600)
		_ = os.WriteFile(metaFile, []byte(ct), 0o600)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(raw)
}

// ---------- Vault CRUD & Clip Endpoints ----------

func (s *Server) viralList(_ http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	platform := strings.ToLower(strings.TrimSpace(q.Get("platform")))
	contentType := strings.ToLower(strings.TrimSpace(q.Get("contentType")))
	folder := strings.TrimSpace(q.Get("folder"))
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))
	sortBy := strings.ToLower(strings.TrimSpace(q.Get("sort")))
	favOnly := q.Get("favorite") == "1" || q.Get("favorite") == "true"

	all := s.loadAllViralItems()
	platformCounts := map[string]int{}
	foldersMap := map[string]int{}
	for _, it := range all {
		platformCounts[it.Platform]++
		if it.Folder != "" {
			foldersMap[it.Folder]++
		}
	}

	filtered := make([]viral.Item, 0, len(all))
	for _, it := range all {
		if platform != "" && platform != "all" && it.Platform != platform {
			continue
		}
		if contentType != "" && contentType != "all" && it.ContentType != contentType {
			continue
		}
		if folder != "" && it.Folder != folder {
			continue
		}
		if favOnly && !it.Favorite {
			continue
		}
		if search != "" {
			hay := strings.ToLower(it.Title + " " + it.Summary + " " + it.RawText + " " + it.AuthorName + " " + it.Notes + " " + strings.Join(it.Tags, " "))
			if !strings.Contains(hay, search) {
				continue
			}
		}
		filtered = append(filtered, it)
	}

	sort.Slice(filtered, func(i, j int) bool {
		switch sortBy {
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
		return filtered[i].UpdatedAt > filtered[j].UpdatedAt
	})

	folders := make([]string, 0, len(foldersMap))
	for f := range foldersMap {
		folders = append(folders, f)
	}
	sort.Strings(folders)

	return map[string]any{
		"items":          filtered,
		"total":          len(all),
		"filteredTotal":  len(filtered),
		"platformCounts": platformCounts,
		"folders":        folders,
	}, nil
}

type viralUpsertReq struct {
	Platform        string          `json:"platform"`
	ContentType     string          `json:"contentType"`
	CanonicalKey    string          `json:"canonicalKey"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary"`
	RawText         string          `json:"rawText"`
	SourceURL       string          `json:"sourceUrl"`
	AuthorName      string          `json:"authorName"`
	AuthorHandle    string          `json:"authorHandle"`
	CoverURL        string          `json:"coverUrl"`
	CoverDataURL    string          `json:"coverDataUrl"`
	Images          []string        `json:"images"`          // data:image/... strings
	LocalImagePaths []string        `json:"localImagePaths"` // paths under appdir (e.g. from remix.js)
	EvidenceDataURL string          `json:"evidenceDataUrl"`
	PublishedAt     string          `json:"publishedAt"`
	Category        string          `json:"category"`
	Folder          string          `json:"folder"`
	Tags            []string        `json:"tags"`
	Notes           string          `json:"notes"`
	IngestMode      string          `json:"ingestMode"`
	SourceExtID     string          `json:"sourceExtId"`
	Metrics         *viral.Metrics  `json:"metrics"`
	Likes           any             `json:"likes"`
	Collects        any             `json:"collects"`
	Comments        any             `json:"comments"`
	Shares          any             `json:"shares"`
	Views           any             `json:"views"`
	Heat            any             `json:"heat"`
	DurationSec     int             `json:"durationSec"`
	ImageCount      int             `json:"imageCount"`
	Analysis        *viral.Analysis `json:"analysis"`
	Extra           map[string]any  `json:"extra"`
}

func (s *Server) upsertViralFromRequest(ctx context.Context, req viralUpsertReq, defaultIngest string) (viral.Item, bool, error) {
	platform := viral.NormalizePlatform(req.Platform)
	if (platform == "" || platform == viral.PlatformOther) && req.SourceURL != "" {
		platform = viral.InferPlatformFromURL(req.SourceURL)
	}
	contentType := viral.InferContentType(platform, req.ContentType)
	cleanURL := viral.CanonicalizeURL(req.SourceURL)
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

	coverPath := ""
	if strings.TrimSpace(req.CoverDataURL) != "" {
		if saved, err := persistViralDataURL(req.CoverDataURL, "cover"); err == nil {
			coverPath = saved
		}
	}
	if coverPath == "" && len(imgPaths) > 0 {
		coverPath = imgPaths[0]
	}
	if coverPath == "" && strings.TrimSpace(req.CoverURL) != "" && (existing == nil || existing.CoverPath == "") {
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
		}
		if strings.TrimSpace(req.CoverURL) != "" {
			item.CoverURL = strings.TrimSpace(req.CoverURL)
		}
		if len(imgPaths) > 0 {
			item.ImagePaths = imgPaths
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
			ImagePaths:   imgPaths,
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

	if strings.TrimSpace(item.Title) == "" && strings.TrimSpace(item.Summary) == "" && strings.TrimSpace(item.RawText) == "" && item.CoverPath == "" && item.SourceURL == "" {
		return viral.Item{}, false, bad("请至少提供标题、链接、描述或封面图")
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

func (s *Server) viralClip(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req viralUpsertReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	item, merged, err := s.upsertViralFromRequest(r.Context(), req, "clipper")
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "item": item, "merged": merged}, nil
}

func (s *Server) viralPush(_ http.ResponseWriter, r *http.Request) (any, error) {
	sourceID := strings.TrimSpace(r.PathValue("sourceId"))
	if !viral.ValidSourceID(sourceID) {
		return nil, bad("无效的信源 ID")
	}
	var req struct {
		Items      []viral.FeedItem `json:"items"`
		Item       *viral.FeedItem  `json:"item"`
		SaveToVault bool            `json:"saveToVault"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	items := req.Items
	if req.Item != nil {
		items = append(items, *req.Item)
	}
	if len(items) == 0 {
		return nil, bad("请提供至少一条推送条目")
	}
	reg := s.viralRegistry()
	if _, err := reg.Load(s.viralSourcesDir(), sourceID); err != nil {
		// Auto-register a push source if not yet created so external tools work smoothly.
		_ = reg.Save(s.viralSourcesDir(), &viral.SourceManifest{
			ID:      sourceID,
			Name:    "外部推送 · " + sourceID,
			Driver:  viral.DriverPush,
			Mode:    viral.ModePush,
			Enabled: true,
		})
	}
	added, err := reg.AppendPushItems(s.viralSourcesDir(), sourceID, items)
	if err != nil {
		return nil, bad(err.Error())
	}
	savedCount := 0
	if req.SaveToVault {
		for _, fi := range items {
			_, _, err := s.upsertViralFromRequest(r.Context(), viralUpsertReq{
				Platform:     fi.Platform,
				ContentType:  fi.ContentType,
				CanonicalKey: fi.CanonicalKey,
				Title:        fi.Title,
				Summary:      fi.Summary,
				SourceURL:    fi.SourceURL,
				AuthorName:   fi.AuthorName,
				AuthorHandle: fi.AuthorHandle,
				CoverURL:     fi.CoverURL,
				PublishedAt:  fi.PublishedAt,
				Category:     fi.Category,
				Tags:         fi.Tags,
				IngestMode:   "push",
				SourceExtID:  sourceID,
				Metrics:      &fi.Metrics,
			}, "push")
			if err == nil {
				savedCount++
			}
		}
	}
	s.trackViralFeature("viral_source_used", map[string]any{"driver": viral.DriverPush, "action": "push"})
	return map[string]any{"ok": true, "sourceId": sourceID, "added": added, "savedToVault": savedCount}, nil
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
		Title        *string         `json:"title"`
		Summary      *string         `json:"summary"`
		RawText      *string         `json:"rawText"`
		SourceURL    *string         `json:"sourceUrl"`
		AuthorName   *string         `json:"authorName"`
		Platform     *string         `json:"platform"`
		ContentType  *string         `json:"contentType"`
		Category     *string         `json:"category"`
		Folder       *string         `json:"folder"`
		Tags         *[]string       `json:"tags"`
		Notes        *string         `json:"notes"`
		Favorite     *bool           `json:"favorite"`
		Metrics      *viral.Metrics  `json:"metrics"`
		Analysis     *viral.Analysis `json:"analysis"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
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
		it.SourceURL = viral.CanonicalizeURL(*req.SourceURL)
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
	if err := s.DB.DeleteDocHard(viralDocKind, id); err != nil {
		return nil, err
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
	s.remix.Lock()
	s.remix.note = map[string]any{
		"refs":         refs,
		"strength":     65,
		"title":        it.Title,
		"text":         firstStr(it.RawText, it.Summary),
		"sourceUrl":    it.SourceURL,
		"authorName":   it.AuthorName,
		"authorHandle": it.AuthorHandle,
		"metrics":      it.Metrics,
		"viralId":      it.ID,
		"total":        len(refs),
	}
	s.remix.Unlock()
	s.trackViralFeature("viral_convert", map[string]any{"target": "remix", "platform": it.Platform})
	return map[string]any{"ok": true, "count": len(refs)}, nil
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

func mostlyChinese(s string) bool {
	var han, latin int
	for _, r := range s {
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
		ModelRef string `json:"modelRef"`
	}
	_ = decode(r, &req)

	promptText := fmt.Sprintf(`你是一位资深的跨平台爆款内容拆解编辑。请拆解以下爆款素材的传播基因，并严格输出一个 JSON 对象（不要输出 Markdown 代码块）：
{
  "hookFormula": "一句话提炼标题/前3秒钩子公式（可套用模板）",
  "whyItWorked": "100-180字讲透它为什么能引发高互动/收藏/转发（切中什么痛点、反差或情绪价值）",
  "structure": ["第1步：开头钩子...", "第2步：核心干货/反转...", "第3步：收尾互动..."],
  "visualStyleNotes": "封面/配图的构图、配色、大字排版与视觉抓手建议",
  "recommendedStyles": ["推荐适合手绘风复刻的视觉风格关键词或画风编号，2-3个"],
  "titleTemplates": ["可直接套用到其他选题的3个爆款标题公式"]
}

素材信息：
- 平台：%s（形态：%s）
- 标题：%s
- 作者：%s
- 互动数据：浏览 %d / 点赞 %d / 收藏 %d / 评论 %d / 转发 %d
- 简介与正文：%s`,
		it.Platform, it.ContentType, it.Title, it.AuthorName,
		it.Metrics.Views, it.Metrics.Likes, it.Metrics.Collects, it.Metrics.Comments, it.Metrics.Shares,
		firstNRunes(firstStr(it.RawText, it.Summary), 2500),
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

	rawOut, _, err := s.runRemixLLM(r.Context(), capability, req.ModelRef, promptText, imageURLs, imagePaths, 1800, "viral_analyze")
	if err != nil && capability == "vision" {
		// Graceful fallback to text-only if user only has a text model configured.
		rawOut, _, err = s.runRemixLLM(r.Context(), "text", req.ModelRef, promptText, nil, nil, 1800, "viral_analyze")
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

// ---------- Universal Source Extensions API ----------

func (s *Server) viralSourcesList(_ http.ResponseWriter, _ *http.Request) (any, error) {
	reg := s.viralRegistry()
	reg.EnsureDefaultSources(s.viralSourcesDir())
	list := reg.List(s.viralSourcesDir(), func(sourceID, key string) bool {
		return secrets.Has(viralSecretKey(sourceID, key))
	})
	if list == nil {
		list = []viral.SourceStatus{}
	}
	return map[string]any{
		"sources": list,
		"dir":     s.viralSourcesDir(),
	}, nil
}

func (s *Server) viralSourcesSave(_ http.ResponseWriter, r *http.Request) (any, error) {
	var m viral.SourceManifest
	if err := decode(r, &m); err != nil {
		return nil, err
	}
	if strings.TrimSpace(m.ID) == "" {
		m.ID = viral.SanitizeSourceID(m.Name)
	}
	// Preserve existing trust hash only if command did not change.
	reg := s.viralRegistry()
	if old, err := reg.Load(s.viralSourcesDir(), m.ID); err == nil {
		if m.Driver == viral.DriverCommand && old.TrustedHash == m.CommandFingerprint() {
			m.TrustedHash = old.TrustedHash
		} else if m.Driver == viral.DriverCommand {
			m.TrustedHash = ""
		}
		if m.InstalledAt == "" {
			m.InstalledAt = old.InstalledAt
		}
	} else if m.Driver == viral.DriverCommand {
		m.TrustedHash = ""
	}
	if err := reg.Save(s.viralSourcesDir(), &m); err != nil {
		return nil, bad(err.Error())
	}
	s.trackViralFeature("viral_source_used", map[string]any{"driver": m.Driver, "action": "save"})
	st := reg.BuildStatus(&m, func(sourceID, key string) bool { return secrets.Has(viralSecretKey(sourceID, key)) })
	return map[string]any{"ok": true, "source": st}, nil
}

func (s *Server) viralSourcesPatch(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	reg := s.viralRegistry()
	m, err := reg.Load(s.viralSourcesDir(), id)
	if err != nil {
		return nil, notFound("信源扩展不存在")
	}
	var req struct {
		Enabled      *bool           `json:"enabled"`
		Name         *string         `json:"name"`
		Description  *string         `json:"description"`
		CacheMinutes *int            `json:"cacheMinutes"`
		Config       json.RawMessage `json:"config"`
		SettingsVal  map[string]any  `json:"settingsVal"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Enabled != nil {
		m.Enabled = *req.Enabled
	}
	if req.Name != nil {
		m.Name = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		m.Description = strings.TrimSpace(*req.Description)
	}
	if req.CacheMinutes != nil {
		m.CacheMinutes = *req.CacheMinutes
	}
	if len(bytes.TrimSpace(req.Config)) > 0 {
		m.Config = req.Config
		if m.Driver == viral.DriverCommand && m.TrustedHash != m.CommandFingerprint() {
			m.TrustedHash = ""
		}
	}
	if req.SettingsVal != nil {
		if m.SettingsVal == nil {
			m.SettingsVal = map[string]any{}
		}
		for k, v := range req.SettingsVal {
			m.SettingsVal[k] = v
		}
	}
	if err := reg.Save(s.viralSourcesDir(), m); err != nil {
		return nil, bad(err.Error())
	}
	st := reg.BuildStatus(m, func(sourceID, key string) bool { return secrets.Has(viralSecretKey(sourceID, key)) })
	return map[string]any{"ok": true, "source": st}, nil
}

func (s *Server) viralSourcesDelete(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	reg := s.viralRegistry()
	if m, err := reg.Load(s.viralSourcesDir(), id); err == nil {
		for _, sf := range m.Settings {
			if sf.Type == "secret" {
				_ = secrets.Delete(viralSecretKey(id, sf.Key))
			}
		}
	}
	if err := reg.Delete(s.viralSourcesDir(), id); err != nil {
		return nil, bad(err.Error())
	}
	return map[string]any{"ok": true, "id": id}, nil
}

func (s *Server) viralSourcesTrust(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	reg := s.viralRegistry()
	m, err := reg.ApproveCommand(s.viralSourcesDir(), id)
	if err != nil {
		return nil, bad(err.Error())
	}
	st := reg.BuildStatus(m, func(sourceID, key string) bool { return secrets.Has(viralSecretKey(sourceID, key)) })
	return map[string]any{"ok": true, "source": st}, nil
}

func (s *Server) viralSourcesSaveSecrets(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	reg := s.viralRegistry()
	m, err := reg.Load(s.viralSourcesDir(), id)
	if err != nil {
		return nil, notFound("信源扩展不存在")
	}
	var req struct {
		Secrets map[string]string `json:"secrets"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	for k, v := range req.Secrets {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if strings.TrimSpace(v) == "" {
			_ = secrets.Delete(viralSecretKey(id, k))
		} else if err := secrets.Set(viralSecretKey(id, k), v); err != nil {
			return nil, bad("保存密钥失败：" + err.Error())
		}
	}
	st := reg.BuildStatus(m, func(sourceID, key string) bool { return secrets.Has(viralSecretKey(sourceID, key)) })
	return map[string]any{"ok": true, "source": st}, nil
}

func (s *Server) viralSourcesImportDir(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	p := strings.TrimSpace(req.Path)
	if p == "" {
		picker, ok := s.Host.(directoryPickerHost)
		if !ok {
			return nil, bad("请提供本地扩展目录路径")
		}
		picked, err := picker.PickDirectory()
		if err != nil {
			return nil, bad(err.Error())
		}
		p = strings.TrimSpace(picked)
		if p == "" {
			return map[string]any{"ok": false, "canceled": true}, nil
		}
	}
	reg := s.viralRegistry()
	m, err := reg.ImportFromDir(s.viralSourcesDir(), p)
	if err != nil {
		return nil, bad(err.Error())
	}
	s.trackViralFeature("viral_source_used", map[string]any{"driver": m.Driver, "action": "install"})
	st := reg.BuildStatus(m, func(sourceID, key string) bool { return secrets.Has(viralSecretKey(sourceID, key)) })
	return map[string]any{"ok": true, "source": st}, nil
}

func (s *Server) viralSourcesImportZip(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ZipBase64 string `json:"zipBase64"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	b64 := strings.TrimSpace(req.ZipBase64)
	if idx := strings.IndexByte(b64, ','); idx >= 0 && strings.HasPrefix(b64, "data:") {
		b64 = b64[idx+1:]
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, bad("ZIP 编码无效")
	}
	reg := s.viralRegistry()
	m, err := reg.ImportFromZip(s.viralSourcesDir(), raw)
	if err != nil {
		return nil, bad(err.Error())
	}
	s.trackViralFeature("viral_source_used", map[string]any{"driver": m.Driver, "action": "install"})
	st := reg.BuildStatus(m, func(sourceID, key string) bool { return secrets.Has(viralSecretKey(sourceID, key)) })
	return map[string]any{"ok": true, "source": st}, nil
}

func (s *Server) viralSourcesRun(_ http.ResponseWriter, r *http.Request) (any, error) {
	return s.execViralSource(r, false)
}

func (s *Server) viralSourcesTest(_ http.ResponseWriter, r *http.Request) (any, error) {
	return s.execViralSource(r, true)
}

func (s *Server) execViralSource(r *http.Request, isTest bool) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	reg := s.viralRegistry()
	m, err := reg.Load(s.viralSourcesDir(), id)
	if err != nil {
		return nil, notFound("信源扩展不存在")
	}
	var req struct {
		Inputs     map[string]any `json:"inputs"`
		Query      string         `json:"query"`
		Category   string         `json:"category"`
		Limit      int            `json:"limit"`
		Offset     int            `json:"offset"`
		ForceFresh bool           `json:"forceFresh"`
		ModelRef   string         `json:"modelRef"`
	}
	_ = decode(r, &req)
	if isTest {
		req.ForceFresh = true
		if req.Limit <= 0 || req.Limit > 10 {
			req.Limit = 10
		}
	}

	secMap := map[string]string{}
	for _, sf := range m.Settings {
		if sf.Type == "secret" {
			if v, err := secrets.Get(viralSecretKey(id, sf.Key)); err == nil && v != "" {
				secMap[sf.Key] = v
			}
		}
	}

	res, err := reg.Run(r.Context(), s.viralSourcesDir(), id, viral.RunOptions{
		Inputs:     req.Inputs,
		Secrets:    secMap,
		ForceFresh: req.ForceFresh,
		Query:      req.Query,
		Category:   req.Category,
		Limit:      req.Limit,
		Offset:     req.Offset,
		OnProgress: func(ev viral.ProgressEvent) {
			s.Emit("viral_source_progress", map[string]any{
				"sourceId": id,
				"percent":  ev.Percent,
				"message":  ev.Message,
			})
		},
	})
	if err != nil {
		return nil, bad(err.Error())
	}

	// Host-side LLM brief generation so adapters (e.g. 30-day research scripts)
	// can reuse the user's configured model without duplicating API keys.
	if !isTest && m.PostProcess != nil && m.PostProcess.GenerateBrief && strings.TrimSpace(res.Brief) == "" && len(res.Items) > 0 {
		if brief, bErr := s.synthesizeSourceBrief(r.Context(), m, res.Items, req.ModelRef); bErr == nil && brief != "" {
			res.Brief = brief
		}
	}

	action := "refresh"
	if m.Mode == viral.ModeSearch {
		action = "search"
	}
	if isTest {
		action = "test"
	}
	s.trackViralFeature("viral_source_used", map[string]any{"driver": m.Driver, "action": action})
	return res, nil
}

func (s *Server) synthesizeSourceBrief(ctx context.Context, m *viral.SourceManifest, items []viral.FeedItem, modelRef string) (string, error) {
	var sb strings.Builder
	maxN := min(len(items), 18)
	for i := 0; i < maxN; i++ {
		it := items[i]
		sb.WriteString(fmt.Sprintf("%d. [%s] %s（作者:%s，赞:%d，播:%d，热:%d）\n   摘要：%s\n",
			i+1, it.Platform, it.Title, it.AuthorName, it.Metrics.Likes, it.Metrics.Views, it.Metrics.Heat, firstNRunes(it.Summary, 160)))
	}
	hint := firstStr(m.PostProcess.PromptHint, "请用中文总结以上高互动讨论的核心共识、争议观点、高频金句，并给出 3 个适合公众号/小红书/短视频切入的爆款选题角度。")
	promptText := fmt.Sprintf(`你是一位资深内容情报主编。请基于以下信源「%s」抓取的高互动素材，输出一份精炼、信息密度高的 Markdown 简报，严格输出 JSON：{"brief": "Markdown 正文"}。
写作要求：%s

素材列表：
%s`, m.Name, hint, sb.String())

	raw, _, err := s.runRemixLLM(ctx, "text", modelRef, promptText, nil, nil, 1800, "viral_source_brief")
	if err != nil {
		return "", err
	}
	var out struct {
		Brief string `json:"brief"`
	}
	if err := unmarshalLooseJSON(raw, &out); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.Brief), nil
}

// ---------- Format 1 Viral Source Markets ----------

func (s *Server) loadViralMarkets() []viral.MarketSource {
	if s.DB == nil {
		return nil
	}
	var list []viral.MarketSource
	if err := s.DB.GetKV(viralMarketsKVKey, &list); err != nil {
		return nil
	}
	return list
}

func (s *Server) saveViralMarkets(list []viral.MarketSource) error {
	return s.DB.SetKV(viralMarketsKVKey, list)
}

func (s *Server) viralMarketsList(_ http.ResponseWriter, r *http.Request) (any, error) {
	reg := s.viralRegistry()
	reg.EnsureDefaultSources(s.viralSourcesDir())
	userMarkets := s.loadViralMarkets()
	markets := make([]viral.MarketSource, 0, len(userMarkets)+1)
	hasOfficial := false
	for _, um := range userMarkets {
		if um.ID == viral.OfficialMarketID || strings.EqualFold(um.URL, viral.OfficialMarketGitHubURL) {
			hasOfficial = true
		}
		markets = append(markets, um)
	}
	if !hasOfficial {
		markets = append([]viral.MarketSource{viral.DefaultOfficialMarket()}, markets...)
	}

	installed := map[string]bool{}
	for _, st := range reg.List(s.viralSourcesDir(), nil) {
		installed[st.ID] = true
	}
	type marketResp struct {
		Source   viral.MarketSource  `json:"source"`
		Title    string              `json:"title,omitempty"`
		Official bool                `json:"official,omitempty"`
		Entries  []viral.MarketEntry `json:"entries"`
		Error    string              `json:"error,omitempty"`
	}
	results := make([]marketResp, 0, len(markets))
	hc := netutil.NewClient(8 * time.Second)
	for _, ms := range markets {
		isOfficial := ms.ID == viral.OfficialMarketID || strings.EqualFold(ms.URL, viral.OfficialMarketGitHubURL)
		mr := marketResp{Source: ms, Official: isOfficial, Entries: []viral.MarketEntry{}}
		if ms.Enabled {
			idx, err := viral.FetchMarketIndex(r.Context(), hc, ms)
			if err != nil {
				if isOfficial {
					mr.Title = "手绘风官方爆款信源库（内置镜像）"
					mr.Entries = viral.BuiltinOfficialCatalog()
				} else {
					mr.Error = err.Error()
				}
			} else {
				mr.Title = firstStr(idx.Title.Label(), ms.Name)
				mr.Entries = idx.Sources
			}
		}
		results = append(results, mr)
	}
	return map[string]any{
		"markets":   results,
		"installed": installed,
		"repoUrl":   viral.OfficialMarketRepoURL,
	}, nil
}

func (s *Server) viralMarketsAdd(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Name    string            `json:"name"`
		URL     string            `json:"url"`
		Mirrors map[string]string `json:"mirrors"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	u := strings.TrimSpace(req.URL)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return nil, bad("请提供有效的 http(s) 市场索引 URL")
	}
	list := s.loadViralMarkets()
	id := viral.SanitizeSourceID(firstStr(req.Name, "market-"+strconv.FormatInt(time.Now().Unix(), 10)))
	for _, m := range list {
		if strings.EqualFold(m.URL, u) {
			return nil, bad("该市场索引已订阅")
		}
	}
	list = append(list, viral.MarketSource{
		ID:      id,
		Name:    firstStr(strings.TrimSpace(req.Name), u),
		URL:     u,
		Mirrors: req.Mirrors,
		Enabled: true,
	})
	if err := s.saveViralMarkets(list); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": id}, nil
}

func (s *Server) viralMarketsRemove(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	list := s.loadViralMarkets()
	next := make([]viral.MarketSource, 0, len(list))
	for _, m := range list {
		if m.ID != id {
			next = append(next, m)
		}
	}
	if err := s.saveViralMarkets(next); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": id}, nil
}

func (s *Server) viralMarketsInstall(_ http.ResponseWriter, r *http.Request) (any, error) {
	var entry viral.MarketEntry
	if err := decode(r, &entry); err != nil {
		return nil, err
	}
	reg := s.viralRegistry()
	var (
		m   *viral.SourceManifest
		err error
	)
	if strings.TrimSpace(entry.Source.URL) != "" {
		m, err = reg.InstallFromMarket(r.Context(), netutil.NewClient(15*time.Second), s.viralSourcesDir(), entry)
	}
	if err != nil || m == nil {
		if bm, ok, bErr := reg.InstallBuiltinPreset(s.viralSourcesDir(), entry.ID); ok && bErr == nil {
			m, err = bm, nil
		}
	}
	if err != nil || m == nil {
		if err == nil {
			err = bad("缺少扩展安装地址")
		}
		return nil, bad(err.Error())
	}
	s.trackViralFeature("viral_source_used", map[string]any{"driver": m.Driver, "action": "install"})
	st := reg.BuildStatus(m, func(sourceID, key string) bool { return secrets.Has(viralSecretKey(sourceID, key)) })
	return map[string]any{"ok": true, "source": st}, nil
}
