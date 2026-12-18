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
	"sync"
	"sync/atomic"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/site"
)

const (
	remoteImgTTL           = 30 * 24 * time.Hour // static /images/, /uploads/, /generated/ previews (#257)
	remoteAvatarImgTTL     = 24 * time.Hour
	maxRemoteImgBytes      = 15 << 20
	remoteBreakerThreshold = 5
	remoteBreakerCooldown  = 10 * time.Second
	remoteNegCacheTTL      = 60 * time.Second
	remoteNegCacheMaxSize  = 512
)

type remoteNegEntry struct {
	status    int
	expiresAt time.Time
}

func (s *Server) remoteNegCacheKey(targetURL string) string {
	fp := ""
	if s != nil && s.Site != nil {
		fp = s.Site.TokenFingerprint()
	}
	return fp + "\n" + targetURL
}

func (s *Server) getRemoteNegStatus(targetURL string) (int, bool) {
	if s == nil {
		return 0, false
	}
	key := s.remoteNegCacheKey(targetURL)
	now := time.Now()
	s.remoteNegMu.Lock()
	defer s.remoteNegMu.Unlock()
	if s.remoteNegCache == nil {
		return 0, false
	}
	ent, ok := s.remoteNegCache[key]
	if !ok {
		return 0, false
	}
	if !now.Before(ent.expiresAt) {
		delete(s.remoteNegCache, key)
		return 0, false
	}
	return ent.status, true
}

func (s *Server) recordRemoteNegStatus(targetURL string, status int) {
	if s == nil || (status != http.StatusNotFound && status != http.StatusGone) {
		return
	}
	key := s.remoteNegCacheKey(targetURL)
	now := time.Now()
	s.remoteNegMu.Lock()
	defer s.remoteNegMu.Unlock()
	if s.remoteNegCache == nil {
		s.remoteNegCache = map[string]remoteNegEntry{}
	}
	if len(s.remoteNegCache) >= remoteNegCacheMaxSize {
		for k, ent := range s.remoteNegCache {
			if !now.Before(ent.expiresAt) {
				delete(s.remoteNegCache, k)
			}
		}
		if len(s.remoteNegCache) >= remoteNegCacheMaxSize {
			var oldestKey string
			var oldestExp time.Time
			for k, ent := range s.remoteNegCache {
				if oldestKey == "" || ent.expiresAt.Before(oldestExp) {
					oldestKey = k
					oldestExp = ent.expiresAt
				}
			}
			if oldestKey != "" {
				delete(s.remoteNegCache, oldestKey)
			}
		}
	}
	s.remoteNegCache[key] = remoteNegEntry{
		status:    status,
		expiresAt: now.Add(remoteNegCacheTTL),
	}
}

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

// shouldTripRemoteBreaker returns false for caller cancellations and slow-link
// timeouts so sluggish networks do not cascade into a host-wide 503 blackout (#321).
func shouldTripRemoteBreaker(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return true
}

func remoteImgCachePath(targetURL string) string {
	sum := sha256.Sum256([]byte(targetURL))
	key := hex.EncodeToString(sum[:])
	return filepath.Join(appdir.Cache(), "remote-img", key[:2], key+".img")
}

func (s *Server) fetchRemoteWithRetry(ctx context.Context, targetURL string) ([]byte, string, error) {
	data, ct, err := s.Site.Fetch(ctx, targetURL)
	if err == nil {
		return data, ct, nil
	}
	// Do not amplify retries on 4xx, context cancellation/timeout, or 502/503/504
	// (site.Client.Fetch already performs two bounded retries for 502/503/504 and
	// transient resets) (#520).
	var upstream *site.APIError
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return nil, "", err
	}
	if errors.As(err, &upstream) {
		if upstream.Status >= 400 && upstream.Status < 500 {
			return nil, "", err
		}
		if upstream.Status == http.StatusBadGateway || upstream.Status == http.StatusServiceUnavailable || upstream.Status == http.StatusGatewayTimeout {
			return nil, "", err
		}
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
	if !isSiteMediaPath(u.Path) {
		return "", bad("仅支持代理站点媒体图片路径")
	}
	if width > 0 && isResizableImageExt(u.Path) {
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
		// Static official catalog /images/ thumbnails at w=480 are ~10-18 KB WebP;
		// canonicalize w < 480 onto 480 so Gallery, Create/Canvas pickers, background
		// prewarm, and Cloudflare edge cache share a single hot cache entry (#321).
		if strings.HasPrefix(u.Path, "/images/") && resolvedW < 480 {
			resolvedW = 480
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
	cachePath := remoteImgCachePath(targetURL)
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

	// Layer 2: serve immutable official catalog thumbnails directly from the
	// pre-bundled local gallery-thumbs.zip baseline archive with zero network I/O (#322).
	if s.galleryThumbs != nil {
		if rel, ok := baselinePackRelPath(targetURL); ok {
			if data, found := s.galleryThumbs.Read(rel); found && len(data) > 0 {
				w.Header().Set("Content-Type", detectRemoteImageMIME(data))
				w.Header().Set("Cache-Control", cacheControl)
				w.Header().Set("X-Handraw-Cache", "pack")
				_, _ = w.Write(data)
				return
			}
		}
	}

	if s.Site == nil {
		http.Error(w, "拉取远端缩略图失败", http.StatusBadGateway)
		return
	}
	if negStatus, ok := s.getRemoteNegStatus(targetURL); ok {
		w.Header().Set("X-Handraw-Cache", "neg-hit")
		w.Header().Set("X-Handraw-Upstream-Status", strconv.Itoa(negStatus))
		w.Header().Set("Cache-Control", "private, max-age=60")
		http.Error(w, "远端缩略图不可用", negStatus)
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
		fetcher = newPackImageFetcher(defaultPackImgConcurrency)
	}
	data, ct, err := fetcher.fetch(r.Context(), "remote:"+targetURL, func(fctx context.Context) ([]byte, string, error) {
		return s.fetchRemoteWithRetry(fctx, targetURL)
	})
	if err != nil {
		if r.Context().Err() != nil {
			// Caller navigated away or aborted the image request; do not emit 502/telemetry (#414).
			return
		}
		var upstream *site.APIError
		if errors.As(err, &upstream) && upstream.Status >= 400 && upstream.Status < 500 {
			if upstream.Status == http.StatusNotFound || upstream.Status == http.StatusGone {
				s.recordRemoteNegStatus(targetURL, upstream.Status)
			}
			w.Header().Set("X-Handraw-Upstream-Status", strconv.Itoa(upstream.Status))
			http.Error(w, "远端缩略图不可用", upstream.Status)
			return
		}
		if shouldTripRemoteBreaker(err) {
			s.recordRemoteFailure(hostKey)
		}
		if serveCachedRemoteImage(w, cachePath, "stale", "private, max-age=60") {
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			w.Header().Set("X-Handraw-Upstream-Status", "timeout")
			http.Error(w, "拉取远端缩略图超时", http.StatusGatewayTimeout)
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
		fetcher = newPackImageFetcher(defaultPackImgConcurrency)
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

// collectGalleryPrewarmURLs gathers canonical w=480 thumbnail URLs for static
// official catalog items (styles, layouts, colors, tones) in visual priority
// order so opening Gallery hits the local disk cache instead of cold network (#321).
func (s *Server) collectGalleryPrewarmURLs() []string {
	if s == nil || s.Site == nil {
		return nil
	}
	p := s.Pack()
	if p == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	addRel := func(raw string) {
		clean := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
		if !strings.HasPrefix(clean, "images/") || !allowedPackImageExt(clean) {
			return
		}
		targetURL, err := resolveRemoteMediaURL(s, "/"+clean, 480)
		if err != nil || seen[targetURL] {
			return
		}
		seen[targetURL] = true
		out = append(out, targetURL)
	}
	// Prioritize the first screens of styles and layouts before the long tail.
	const headLimit = 48
	for i, st := range p.Styles {
		if i >= headLimit {
			break
		}
		addRel(st.Image)
	}
	for i, lay := range p.Layouts {
		if i >= headLimit {
			break
		}
		addRel(lay.Image)
	}
	for _, c := range p.Colors {
		addRel(c.Image)
	}
	for _, t := range p.Tones {
		addRel(t.Image)
	}
	for i := headLimit; i < len(p.Styles); i++ {
		addRel(p.Styles[i].Image)
	}
	for i := headLimit; i < len(p.Layouts); i++ {
		addRel(p.Layouts[i].Image)
	}
	return out
}

// prewarmGalleryThumbnails gently populates appdir.Cache()/remote-img with
// uncached static gallery thumbnails using low-priority workers that yield
// whenever foreground image requests are active (#321, #322).
func (s *Server) prewarmGalleryThumbnails(ctx context.Context, urls []string, workers int) int {
	return s.prewarmGalleryThumbnailsForce(ctx, urls, workers, false)
}

type thumbWarmJob struct {
	fetchURL string
	cacheURL string
}

func (s *Server) prewarmGalleryThumbnailsForce(ctx context.Context, urls []string, workers int, forceOverwrite bool) int {
	jobs := make([]thumbWarmJob, 0, len(urls))
	for _, u := range urls {
		jobs = append(jobs, thumbWarmJob{fetchURL: u, cacheURL: u})
	}
	return s.prewarmGalleryThumbnailsJobs(ctx, jobs, workers, forceOverwrite)
}

func (s *Server) prewarmGalleryThumbnailsJobs(ctx context.Context, jobs []thumbWarmJob, workers int, forceOverwrite bool) int {
	if s == nil || s.Site == nil || len(jobs) == 0 {
		return 0
	}
	if workers < 1 {
		workers = 2
	}
	queue := make([]thumbWarmJob, 0, len(jobs))
	for _, job := range jobs {
		cacheURL := job.cacheURL
		if cacheURL == "" {
			cacheURL = job.fetchURL
		}
		fetchURL := job.fetchURL
		if fetchURL == "" {
			fetchURL = cacheURL
		}
		if fetchURL == "" {
			continue
		}
		if !forceOverwrite {
			cachePath := remoteImgCachePath(cacheURL)
			if st, err := os.Stat(cachePath); err == nil && st.Size() > 0 && time.Since(st.ModTime()) < remoteImgTTL {
				continue
			}
			if s.galleryThumbs != nil {
				if rel, ok := baselinePackRelPath(cacheURL); ok && s.galleryThumbs.Has(rel) {
					continue
				}
			}
		}
		queue = append(queue, thumbWarmJob{fetchURL: fetchURL, cacheURL: cacheURL})
	}
	if len(queue) == 0 {
		return 0
	}
	jobsCh := make(chan thumbWarmJob)
	var warmed atomic.Int32
	var consecFail atomic.Int32
	var stopOnce sync.Once
	preCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobsCh {
				fetchURL := job.fetchURL
				cacheURL := job.cacheURL
				if preCtx.Err() != nil {
					return
				}
				// Always yield to foreground user image loads so prewarming never adds contention.
				for s.packImg != nil && s.packImg.foregroundActive() > 0 {
					select {
					case <-preCtx.Done():
						return
					case <-time.After(300 * time.Millisecond):
					}
				}
				if s.remoteBreakerIsOpen(remoteHostKey(fetchURL)) {
					stopOnce.Do(cancel)
					return
				}
				cachePath := remoteImgCachePath(cacheURL)
				if !forceOverwrite {
					if st, err := os.Stat(cachePath); err == nil && st.Size() > 0 && time.Since(st.ModTime()) < remoteImgTTL {
						continue
					}
					if s.galleryThumbs != nil {
						if rel, ok := baselinePackRelPath(cacheURL); ok && s.galleryThumbs.Has(rel) {
							continue
						}
					}
				}
				fctx, fcancel := context.WithTimeout(preCtx, 15*time.Second)
				data, ct, err := s.Site.Fetch(fctx, fetchURL)
				fcancel()
				if err != nil {
					if preCtx.Err() != nil {
						return
					}
					if consecFail.Add(1) >= 6 {
						// Likely offline or unreachable; pause prewarming quietly for this session.
						stopOnce.Do(cancel)
						return
					}
					continue
				}
				consecFail.Store(0)
				if len(data) == 0 || len(data) > maxRemoteImgBytes {
					continue
				}
				if ct == "" || !strings.HasPrefix(strings.ToLower(ct), "image/") {
					ct = detectRemoteImageMIME(data)
				}
				if !strings.HasPrefix(strings.ToLower(ct), "image/") {
					continue
				}
				writeCachedRemoteImage(cachePath, data)
				warmed.Add(1)
				select {
				case <-preCtx.Done():
					return
				case <-time.After(60 * time.Millisecond):
				}
			}
		}()
	}

	go func() {
		defer close(jobsCh)
		for _, u := range queue {
			select {
			case <-preCtx.Done():
				return
			case jobsCh <- u:
			}
		}
	}()
	wg.Wait()
	return int(warmed.Load())
}

// StartGalleryPrewarm schedules an idle, low-priority background pass that:
//  1. Bootstraps gallery-thumbs.zip once for upgraded users without a baseline pack,
//     or incrementally fetches only changed/added thumbnails when a newer manifest exists.
//  2. Gently prewarms any remaining catalog /images/* not yet in Layer 1 or Layer 2 (#321, #322).
func (s *Server) StartGalleryPrewarm(ctx context.Context) {
	if s == nil || s.Site == nil {
		return
	}
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Second):
		}
		s.syncGalleryThumbsPack(ctx)
		urls := s.collectGalleryPrewarmURLs()
		if len(urls) == 0 {
			return
		}
		s.prewarmGalleryThumbnails(ctx, urls, 2)
	}()
}
