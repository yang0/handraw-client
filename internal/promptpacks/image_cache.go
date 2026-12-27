package promptpacks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxPackImageBytes  = 20 << 20 // 20 MiB safety cap per remote image
	thumbMaxWidth      = 480
	thumbJPEGQuality   = 82
	maxImageConcurrent = 6
	hostCooldownTTL    = 90 * time.Second
)

// ImageTarget describes how to resolve or fetch one prompt pack item's image.
type ImageTarget struct {
	PackID          string
	ItemID          string
	PacksDir        string
	WantThumb       bool
	LocalPath       string   // direct file on disk (zip / local dir install)
	LocalSourcePath string   // local full image that can be downscaled to thumb
	URLs            []string // ordered remote candidates
}

var (
	httpClient   = &http.Client{Timeout: 25 * time.Second}
	imgFetchSem  = make(chan struct{}, maxImageConcurrent)
	imgFlightMu  sync.Mutex
	imgFlights   = map[string]*imgFlightCall{}
	hostCoolMu   sync.Mutex
	hostCooldown = map[string]time.Time{}
)

type imgFlightCall struct {
	done chan struct{}
	path string
	err  error
}

// ResetImageBreakers clears host cooldown state (useful in tests).
func ResetImageBreakers() {
	hostCoolMu.Lock()
	hostCooldown = map[string]time.Time{}
	hostCoolMu.Unlock()
}

func isHostCoolingDown(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Host)
	hostCoolMu.Lock()
	until, ok := hostCooldown[host]
	if ok && time.Now().After(until) {
		delete(hostCooldown, host)
		ok = false
	}
	hostCoolMu.Unlock()
	return ok
}

func markHostCooldown(rawURL string) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return
	}
	host := strings.ToLower(u.Host)
	hostCoolMu.Lock()
	hostCooldown[host] = time.Now().Add(hostCooldownTTL)
	hostCoolMu.Unlock()
}

func buildCandidateImageURLs(e packEntry, it Item, wantThumb bool, preferredMirror string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || !isHTTPURL(u) || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	joinBase := func(base, rel string) string {
		base = strings.TrimSpace(base)
		rel = strings.TrimSpace(rel)
		if base == "" || rel == "" {
			return ""
		}
		if isHTTPURL(rel) {
			return rel
		}
		rel = strings.TrimLeft(strings.ReplaceAll(rel, "\\", "/"), "/")
		// Preserve query string (e.g. AtomGit v5 raw API ?ref=main) when joining relative paths.
		if qIdx := strings.IndexByte(base, '?'); qIdx >= 0 {
			prefix := strings.TrimRight(base[:qIdx], "/")
			return prefix + "/" + rel + base[qIdx:]
		}
		return strings.TrimRight(base, "/") + "/" + rel
	}

	thumbRel := strings.TrimSpace(it.Thumb)
	imgRel := strings.TrimSpace(it.Image)

	if wantThumb {
		// 1. Direct remote thumb if specified.
		add(it.RemoteThumb)
		if isHTTPURL(thumbRel) {
			add(thumbRel)
		}
		// 2. Dedicated lightweight thumb mirrors (480px WebP/JPEG):
		// Prefer jsDelivr CDN first to save repo bandwidth quotas, then AtomGit, then GitHub, then legacy Gitee.
		if thumbRel != "" && !isHTTPURL(thumbRel) && len(e.thumbMirrors) > 0 {
			order := []string{"jsdelivr", "cdn", "atomgit", "github", "gitee"}
			if strings.EqualFold(preferredMirror, "github") {
				order = []string{"jsdelivr", "github", "cdn", "atomgit", "gitee"}
			}
			for _, k := range order {
				if base := e.thumbMirrors[k]; base != "" {
					add(joinBase(base, thumbRel))
				}
			}
			for _, base := range e.thumbMirrors {
				add(joinBase(base, thumbRel))
			}
		}
		if thumbRel != "" && !isHTTPURL(thumbRel) && e.imageBaseURL != "" {
			add(joinBase(e.imageBaseURL, thumbRel))
		}
	}

	// Full / fallback image mirrors:
	// Prefer jsDelivr CDN first, then GitHub Raw, then AtomGit, then legacy Gitee as last fallback.
	add(it.RemoteImage)
	if isHTTPURL(imgRel) {
		add(imgRel)
	}
	if imgRel != "" && !isHTTPURL(imgRel) {
		order := []string{"jsdelivr", "cdn", "github", "atomgit", "gitee"}
		if (strings.EqualFold(preferredMirror, "atomgit") || strings.EqualFold(preferredMirror, "gitee")) && wantThumb && len(e.thumbMirrors) == 0 {
			order = []string{"jsdelivr", "cdn", "atomgit", "github", "gitee"}
		}
		for _, k := range order {
			if base := e.imageMirrors[k]; base != "" {
				add(joinBase(base, imgRel))
			}
		}
		if e.imageBaseURL != "" {
			add(joinBase(e.imageBaseURL, imgRel))
		}
		for _, base := range e.imageMirrors {
			add(joinBase(base, imgRel))
		}
	}

	// When viewing full size and the upstream repo only publishes thumbnails in git
	// (e.g. full originals archived in Releases), fall back cleanly to thumb URLs.
	if !wantThumb {
		add(it.RemoteThumb)
		if isHTTPURL(thumbRel) {
			add(thumbRel)
		}
		if thumbRel != "" && !isHTTPURL(thumbRel) {
			for _, k := range []string{"jsdelivr", "cdn", "github", "atomgit", "gitee"} {
				if base := e.thumbMirrors[k]; base != "" {
					add(joinBase(base, thumbRel))
				}
			}
			if e.imageBaseURL != "" {
				add(joinBase(e.imageBaseURL, thumbRel))
			}
			for _, base := range e.thumbMirrors {
				add(joinBase(base, thumbRel))
			}
		}
	}
	return out
}

// EnsureCachedImage resolves an ImageTarget to a local file path, downloading
// and caching (and generating a 480px thumb when requested) on demand.
func EnsureCachedImage(ctx context.Context, target ImageTarget) (string, error) {
	if target.LocalPath != "" {
		if st, err := os.Stat(target.LocalPath); err == nil && !st.IsDir() && st.Size() > 0 {
			return target.LocalPath, nil
		}
	}

	cacheRoot := filepath.Join(target.PacksDir, "cache", target.PackID)
	keyHash := sha256.Sum256([]byte(target.PackID + "|" + target.ItemID))
	stem := hex.EncodeToString(keyHash[:12])
	thumbPath := filepath.Join(cacheRoot, "thumbs", stem+".jpg")
	fullPrefix := filepath.Join(cacheRoot, "full", stem)

	if target.WantThumb {
		if st, err := os.Stat(thumbPath); err == nil && !st.IsDir() && st.Size() > 0 {
			return thumbPath, nil
		}
		// Check if we already have a cached full image we can downscale locally.
		if existingFull := findCachedFull(fullPrefix); existingFull != "" {
			if err := generateThumbFile(existingFull, thumbPath); err == nil {
				return thumbPath, nil
			}
			return existingFull, nil
		}
		if target.LocalSourcePath != "" {
			if err := generateThumbFile(target.LocalSourcePath, thumbPath); err == nil {
				return thumbPath, nil
			}
			return target.LocalSourcePath, nil
		}
	} else {
		if existingFull := findCachedFull(fullPrefix); existingFull != "" {
			return existingFull, nil
		}
	}

	if len(target.URLs) == 0 {
		return "", errors.New("没有可用的远程图片地址")
	}

	flightKey := target.PackID + "|" + target.ItemID
	if target.WantThumb {
		flightKey += "|thumb"
	} else {
		flightKey += "|full"
	}

	imgFlightMu.Lock()
	if call, ok := imgFlights[flightKey]; ok {
		imgFlightMu.Unlock()
		select {
		case <-call.done:
			return call.path, call.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &imgFlightCall{done: make(chan struct{})}
	imgFlights[flightKey] = call
	imgFlightMu.Unlock()

	defer func() {
		imgFlightMu.Lock()
		delete(imgFlights, flightKey)
		imgFlightMu.Unlock()
		close(call.done)
	}()

	// Acquire bounded concurrency slot so rapid scrolling stays smooth.
	select {
	case imgFetchSem <- struct{}{}:
		defer func() { <-imgFetchSem }()
	case <-ctx.Done():
		call.err = ctx.Err()
		return "", call.err
	}

	raw, ext, err := fetchFirstValidImage(ctx, target.URLs)
	if err != nil {
		call.err = err
		return "", err
	}

	if target.WantThumb {
		if err := os.MkdirAll(filepath.Dir(thumbPath), 0o755); err != nil {
			call.err = err
			return "", err
		}
		// If the fetched asset is already small (<= 90KB) and WebP/JPEG from a thumb mirror,
		// store it directly after re-encoding or save as thumb; try downscaling to <=480px JPEG.
		if tErr := generateThumbBytes(raw, thumbPath); tErr == nil {
			call.path = thumbPath
			return thumbPath, nil
		}
		// Fallback: save raw bytes if decoder didn't recognize format (e.g. AVIF).
		rawThumb := filepath.Join(cacheRoot, "thumbs", stem+ext)
		if wErr := writeAtomicFile(rawThumb, raw); wErr != nil {
			call.err = wErr
			return "", wErr
		}
		call.path = rawThumb
		return rawThumb, nil
	}

	fullPath := fullPrefix + ext
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		call.err = err
		return "", err
	}
	if err := writeAtomicFile(fullPath, raw); err != nil {
		call.err = err
		return "", err
	}
	// Also populate thumb opportunistically so list views benefit immediately.
	if _, err := os.Stat(thumbPath); os.IsNotExist(err) {
		_ = os.MkdirAll(filepath.Dir(thumbPath), 0o755)
		_ = generateThumbBytes(raw, thumbPath)
	}
	call.path = fullPath
	return fullPath, nil
}

func findCachedFull(prefix string) string {
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif"} {
		p := prefix + ext
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
			return p
		}
	}
	return ""
}

func fetchFirstValidImage(ctx context.Context, urls []string) ([]byte, string, error) {
	// First pass: skip hosts currently in cooldown; second pass: try cooled hosts as last resort.
	var primary, cooled []string
	for _, u := range urls {
		if isHostCoolingDown(u) {
			cooled = append(cooled, u)
		} else {
			primary = append(primary, u)
		}
	}
	ordered := append(primary, cooled...)
	var lastErr error
	for _, rawURL := range ordered {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Accept", "image/webp,image/png,image/jpeg,image/*,*/*;q=0.5")
		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, rErr := io.ReadAll(io.LimitReader(resp.Body, maxPackImageBytes+1))
		_ = resp.Body.Close()
		if rErr != nil {
			lastErr = rErr
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
			markHostCooldown(rawURL)
			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, rawURL)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		if int64(len(data)) > maxPackImageBytes {
			lastErr = errors.New("图片体积超过上限")
			continue
		}
		ext, ok := sniffValidImageExt(resp.Header.Get("Content-Type"), data)
		if !ok {
			// Guard against HTML login pages or rate-limit text responses.
			markHostCooldown(rawURL)
			lastErr = fmt.Errorf("非有效图片响应 (%s)", resp.Header.Get("Content-Type"))
			continue
		}
		return data, ext, nil
	}
	if lastErr == nil {
		lastErr = errors.New("下载图片失败")
	}
	return nil, "", lastErr
}

func sniffValidImageExt(contentType string, raw []byte) (string, bool) {
	if len(raw) < 12 {
		return "", false
	}
	// Reject HTML / XML / JSON responses regardless of Content-Type.
	head := strings.TrimSpace(string(raw[:minInt(len(raw), 64)]))
	lowHead := strings.ToLower(head)
	if strings.HasPrefix(lowHead, "<!doctype") || strings.HasPrefix(lowHead, "<html") || strings.HasPrefix(lowHead, "{") {
		return "", false
	}
	// Check image magic bytes BEFORE Content-Type (AtomGit v5 raw API serves .png
	// with Content-Type: image/jpeg;charset=UTF-8 while returning exact PNG bytes).
	if raw[0] == 0xFF && raw[1] == 0xD8 && raw[2] == 0xFF {
		return ".jpg", true
	}
	if bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}) {
		return ".png", true
	}
	if bytes.HasPrefix(raw, []byte("GIF87a")) || bytes.HasPrefix(raw, []byte("GIF89a")) {
		return ".gif", true
	}
	if bytes.HasPrefix(raw, []byte("RIFF")) && len(raw) >= 12 && bytes.Equal(raw[8:12], []byte("WEBP")) {
		return ".webp", true
	}
	if len(raw) >= 12 && bytes.Equal(raw[4:8], []byte("ftyp")) {
		brand := string(raw[8:12])
		if brand == "avif" || brand == "avis" || brand == "mif1" {
			return ".avif", true
		}
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(ct, "image/jpeg") {
		return ".jpg", true
	}
	if strings.HasPrefix(ct, "image/png") {
		return ".png", true
	}
	if strings.HasPrefix(ct, "image/webp") {
		return ".webp", true
	}
	return "", false
}

func generateThumbFile(srcPath, dstPath string) error {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}
	return generateThumbBytes(raw, dstPath)
}

func generateThumbBytes(raw []byte, dstPath string) error {
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return errors.New("invalid image dimensions")
	}
	dst := src
	if w > thumbMaxWidth {
		nw := thumbMaxWidth
		nh := int(float64(h) * float64(nw) / float64(w))
		if nh < 1 {
			nh = 1
		}
		rgba := image.NewRGBA(image.Rect(0, 0, nw, nh))
		draw.CatmullRom.Scale(rgba, rgba.Bounds(), src, b, draw.Over, nil)
		dst = rgba
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: thumbJPEGQuality}); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	return writeAtomicFile(dstPath, buf.Bytes())
}

// PackCacheStats returns cached file count and total bytes for a single prompt pack.
func PackCacheStats(packsDir, packID string) (int, int64) {
	dir := filepath.Join(packsDir, "cache", packID)
	files := 0
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, de os.DirEntry, err error) error {
		if err != nil || de.IsDir() {
			return nil
		}
		if info, iErr := de.Info(); iErr == nil {
			files++
			total += info.Size()
		}
		return nil
	})
	return files, total
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
