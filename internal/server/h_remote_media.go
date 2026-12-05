package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/site"
)

const (
	remoteImgTTL           = 30 * 24 * time.Hour // static /images/, /uploads/, /generated/ previews (#257)
	remoteAvatarImgTTL     = 24 * time.Hour
	maxRemoteImgBytes      = 15 << 20
	remoteBreakerThreshold = 4
	remoteBreakerCooldown  = 20 * time.Second
)

type remoteHostBreaker struct {
	failures  int
	openUntil time.Time
}

func remoteHostKey(targetURL string) string {
	u, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil || u.Host == "" {
		return "default"
	}
	return strings.ToLower(u.Hostname())
}

func (s *Server) remoteBreakerIsOpen(host string) bool {
	s.remoteBreakerMu.Lock()
	defer s.remoteBreakerMu.Unlock()
	if s.remoteBreakers == nil {
		return false
	}
	b := s.remoteBreakers[host]
	if b == nil {
		return false
	}
	if !b.openUntil.IsZero() && time.Now().Before(b.openUntil) {
		return true
	}
	if !b.openUntil.IsZero() {
		// Cooldown expired: allow a half-open probe.
		b.openUntil = time.Time{}
		b.failures = remoteBreakerThreshold - 1
	}
	return false
}

func (s *Server) recordRemoteSuccess(host string) {
	s.remoteBreakerMu.Lock()
	defer s.remoteBreakerMu.Unlock()
	if s.remoteBreakers == nil {
		return
	}
	delete(s.remoteBreakers, host)
}

func (s *Server) recordRemoteFailure(host string) {
	s.remoteBreakerMu.Lock()
	defer s.remoteBreakerMu.Unlock()
	if s.remoteBreakers == nil {
		s.remoteBreakers = map[string]*remoteHostBreaker{}
	}
	b := s.remoteBreakers[host]
	if b == nil {
		b = &remoteHostBreaker{}
		s.remoteBreakers[host] = b
	}
	b.failures++
	if b.failures >= remoteBreakerThreshold {
		b.openUntil = time.Now().Add(remoteBreakerCooldown)
	}
}

func (s *Server) fetchRemoteWithRetry(ctx context.Context, targetURL string) ([]byte, string, error) {
	data, ct, err := s.Site.Fetch(ctx, targetURL)
	if err == nil {
		return data, ct, nil
	}
	// Do not retry 4xx responses or canceled client contexts.
	var upstream *site.APIError
	if ctx.Err() != nil || (errors.As(err, &upstream) && upstream.Status >= 400 && upstream.Status < 500) {
		return nil, "", err
	}
	select {
	case <-ctx.Done():
		return nil, "", ctx.Err()
	case <-time.After(200 * time.Millisecond):
	}
	return s.Site.Fetch(ctx, targetURL)
}

func remoteImageCachePolicy(targetURL string) (time.Duration, string) {
	if u, err := url.Parse(targetURL); err == nil && strings.HasPrefix(u.Path, "/avatars/") {
		return remoteAvatarImgTTL, "private, max-age=86400"
	}
	return remoteImgTTL, "private, max-age=604800, immutable"
}

var allowedRemoteThumbWidths = []int{48, 96, 160, 240, 320, 480, 640, 960}

func normalizeRemoteThumbWidth(raw string) int {
	if strings.TrimSpace(raw) == "" {
		return 480
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v <= 0 {
		return 480
	}
	for _, w := range allowedRemoteThumbWidths {
		if v <= w {
			return w
		}
	}
	return allowedRemoteThumbWidths[len(allowedRemoteThumbWidths)-1]
}

func (s *Server) allowedRemoteImageHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if h == "handraw-style.com" || strings.HasSuffix(h, ".handraw-style.com") {
		return true
	}
	if bu, err := url.Parse(s.Site.Base()); err == nil {
		if bh := strings.ToLower(strings.TrimSpace(bu.Hostname())); bh != "" && h == bh {
			return true
		}
	}
	return false
}

func isResizableImageExt(p string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(p)))
	return ext != ".svg" && ext != ".gif"
}

func canonicalSiteImageBase(s *Server, u *url.URL) {
	if s == nil || s.Site == nil || u == nil {
		return
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if (host == "img.handraw-style.com" || host == "static.handraw-style.com") && strings.HasPrefix(u.Path, "/images/") {
		if bu, err := url.Parse(strings.TrimSpace(s.Site.Base())); err == nil && bu.Scheme != "" && bu.Host != "" {
			// img.handraw-style.com serves unresized static alias via Nginx and ignores ?w=;
			// normalize /images/ thumbnail fetches onto the primary SiteBase so Python ?w=480
			// resizing and Cloudflare's edge cache key are reused (#242).
			u.Scheme = bu.Scheme
			u.Host = bu.Host
		}
	}
}

func resolveRemoteMediaURL(s *Server, rawURL string, width int) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", bad("缺少图片地址")
	}
	if strings.HasPrefix(rawURL, "/") {
		if strings.HasPrefix(rawURL, "//") || strings.HasPrefix(rawURL, "/\\") {
			return "", bad("非法的相对图片地址")
		}
		rawURL = s.Site.Base() + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", bad("仅支持 http/https 图片地址")
	}
	if !s.allowedRemoteImageHost(u.Hostname()) {
		return "", &apiError{Status: 403, Msg: "不允许代理访问非站点图片域名"}
	}
	if width > 0 && isSiteMediaPath(u.Path) && isResizableImageExt(u.Path) {
		canonicalSiteImageBase(s, u)
		q := u.Query()
		q.Del("original")
		q.Del("download")
		resolvedW := normalizeRemoteThumbWidth(strconv.Itoa(width))
		if existingW := strings.TrimSpace(q.Get("w")); existingW != "" {
			if parsedW := normalizeRemoteThumbWidth(existingW); parsedW > 0 && parsedW < resolvedW {
				resolvedW = parsedW
			}
		}
		q.Set("w", strconv.Itoa(resolvedW))
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

func isSiteMediaPath(p string) bool {
	for _, prefix := range []string{"/uploads/", "/generated/", "/images/", "/avatars/"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// fileRemote fetches site thumbnails (defaulting to ?w=480) and caches them on
// disk so browsing community feeds avoids repeated origin image bandwidth.
func (s *Server) fileRemote(w http.ResponseWriter, r *http.Request) {
	width := normalizeRemoteThumbWidth(r.URL.Query().Get("w"))
	targetURL, err := resolveRemoteMediaURL(s, r.URL.Query().Get("url"), width)
	if err != nil {
		status := http.StatusBadRequest
		if ae, ok := err.(*apiError); ok && ae.Status > 0 {
			status = ae.Status
		}
		http.Error(w, err.Error(), status)
		return
	}
	s.serveCachedRemoteURL(w, r, targetURL)
}

// serveCachedRemoteURL serves targetURL from the local thumbnail disk cache
// (stale-while-revalidate when expired so cached thumbnails never stall UI
// switches) or lazily fetches it via bounded concurrency + singleflight (#192, #242, #257).
func (s *Server) serveCachedRemoteURL(w http.ResponseWriter, r *http.Request, targetURL string) {
	sum := sha256.Sum256([]byte(targetURL))
	key := hex.EncodeToString(sum[:])
	cachePath := filepath.Join(appdir.Cache(), "remote-img", key[:2], key+".img")
	ttl, cacheControl := remoteImageCachePolicy(targetURL)

	if st, err := os.Stat(cachePath); err == nil && st.Size() > 0 {
		if time.Since(st.ModTime()) < ttl {
			if serveCachedRemoteImage(w, cachePath, "hit", cacheControl) {
				return
			}
		} else if serveCachedRemoteImage(w, cachePath, "stale", "private, max-age=3600") {
			// Stale-while-revalidate: serve local disk cache immediately and refresh
			// asynchronously in the background without blocking page render (#257).
			if s.Site != nil {
				go s.refreshCachedRemoteURL(cachePath, targetURL)
			}
			return
		}
	}

	if s.Site == nil {
		http.Error(w, "拉取远端缩略图失败", http.StatusBadGateway)
		return
	}
	hostKey := remoteHostKey(targetURL)
	if s.remoteBreakerIsOpen(hostKey) {
		if serveCachedRemoteImage(w, cachePath, "stale", "private, max-age=60") {
			return
		}
		w.Header().Set("X-Handraw-Circuit", "open")
		w.Header().Set("Retry-After", "20")
		http.Error(w, "远端图片暂不可用，请稍后重试", http.StatusServiceUnavailable)
		return
	}
	fetcher := s.packImg
	if fetcher == nil {
		fetcher = newPackImageFetcher(4)
	}
	data, ct, err := fetcher.fetch(r.Context(), "remote:"+targetURL, func(fctx context.Context) ([]byte, string, error) {
		return s.fetchRemoteWithRetry(fctx, targetURL)
	})
	if err != nil {
		var upstream *site.APIError
		if errors.As(err, &upstream) && upstream.Status >= 400 && upstream.Status < 500 {
			w.Header().Set("X-Handraw-Upstream-Status", strconv.Itoa(upstream.Status))
			http.Error(w, "远端缩略图不可用", upstream.Status)
			return
		}
		if r.Context().Err() == nil {
			s.recordRemoteFailure(hostKey)
		}
		if serveCachedRemoteImage(w, cachePath, "stale", "private, max-age=60") {
			return
		}
		if errors.As(err, &upstream) && upstream.Status > 0 {
			w.Header().Set("X-Handraw-Upstream-Status", strconv.Itoa(upstream.Status))
		}
		http.Error(w, "拉取远端缩略图失败", http.StatusBadGateway)
		return
	}
	s.recordRemoteSuccess(hostKey)
	if len(data) == 0 || len(data) > maxRemoteImgBytes {
		http.Error(w, "远端图片尺寸异常", http.StatusBadGateway)
		return
	}
	detected := detectRemoteImageMIME(data)
	if ct == "" || !strings.HasPrefix(strings.ToLower(ct), "image/") {
		ct = detected
	}
	if !strings.HasPrefix(strings.ToLower(ct), "image/") {
		http.Error(w, "远端响应不是图片", http.StatusBadGateway)
		return
	}

	writeCachedRemoteImage(cachePath, data)

	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("X-Handraw-Cache", "miss")
	_, _ = w.Write(data)
}

func (s *Server) refreshCachedRemoteURL(cachePath, targetURL string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	fetcher := s.packImg
	if fetcher == nil {
		fetcher = newPackImageFetcher(4)
	}
	data, ct, err := fetcher.fetch(ctx, "remote:"+targetURL, func(fctx context.Context) ([]byte, string, error) {
		return s.Site.Fetch(fctx, targetURL)
	})
	if err != nil || len(data) == 0 || len(data) > maxRemoteImgBytes {
		return
	}
	detected := detectRemoteImageMIME(data)
	if ct == "" || !strings.HasPrefix(strings.ToLower(ct), "image/") {
		ct = detected
	}
	if !strings.HasPrefix(strings.ToLower(ct), "image/") {
		return
	}
	writeCachedRemoteImage(cachePath, data)
}

func writeCachedRemoteImage(cachePath string, data []byte) {
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err == nil {
		if tmpFile, tErr := os.CreateTemp(filepath.Dir(cachePath), ".img-*.tmp"); tErr == nil {
			tmpPath := tmpFile.Name()
			_, wErr := tmpFile.Write(data)
			cErr := tmpFile.Close()
			if wErr == nil && cErr == nil {
				if rErr := os.Rename(tmpPath, cachePath); rErr != nil {
					_ = os.Remove(tmpPath)
				}
			} else {
				_ = os.Remove(tmpPath)
			}
		}
	}
}

func serveCachedRemoteImage(w http.ResponseWriter, path, status, cacheControl string) bool {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return false
	}
	w.Header().Set("Content-Type", detectRemoteImageMIME(data))
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("X-Handraw-Cache", status)
	_, _ = w.Write(data)
	return true
}

func detectRemoteImageMIME(b []byte) string {
	ct := http.DetectContentType(b)
	if strings.HasPrefix(ct, "image/") {
		return ct
	}
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return "image/webp"
	}
	return ct
}
