package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yang0/handraw-client/internal/appdir"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxLocalPreviewSourceBytes = 50 << 20
	maxLocalPreviewWidth       = 960
)

func clampLocalPreviewWidth(w int) int {
	if w <= 0 {
		return 0
	}
	if w > maxLocalPreviewWidth {
		return maxLocalPreviewWidth
	}
	for _, bucket := range allowedRemoteThumbWidths {
		if w <= bucket {
			return bucket
		}
	}
	return maxLocalPreviewWidth
}

func localFileETag(st os.FileInfo) string {
	if st == nil {
		return ""
	}
	return fmt.Sprintf(`W/"%x-%x"`, st.ModTime().UnixNano(), st.Size())
}

// localCacheControl returns immutable long-lived caching ONLY when the caller
// attaches an explicit content/image version parameter (?v=...), and falls back
// to ETag revalidation (no-cache) for unversioned local file paths that may be
// overwritten on redraw (#332).
func localCacheControl(r *http.Request) string {
	if r != nil && strings.TrimSpace(r.URL.Query().Get("v")) != "" {
		return "private, max-age=604800, immutable"
	}
	return "private, no-cache"
}

func checkLocalETagNotModified(w http.ResponseWriter, r *http.Request, etag string) bool {
	if etag == "" {
		return false
	}
	w.Header().Set("ETag", etag)
	if r == nil {
		return false
	}
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm != "" && inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}

// serveLocalPreview writes a compressed JPEG preview (longest edge <= maxEdge,
// capped at 960px) cached under appdir.Cache()/local-preview, never mutating
// the original file on disk (#256, #332).
func serveLocalPreview(w http.ResponseWriter, r *http.Request, clean string, st os.FileInfo, reqW int) bool {
	maxEdge := clampLocalPreviewWidth(reqW)
	if maxEdge <= 0 || !isResizableImageExt(clean) || st.Size() <= 0 || st.Size() > maxLocalPreviewSourceBytes {
		return false
	}
	etag := fmt.Sprintf(`W/"p-%x-%x-%d"`, st.ModTime().UnixNano(), st.Size(), maxEdge)
	cacheCtrl := localCacheControl(r)
	w.Header().Set("Cache-Control", cacheCtrl)
	if checkLocalETagNotModified(w, r, etag) {
		return true
	}
	rawKey := fmt.Sprintf("v1\x00%s\x00%d\x00%d\x00%d", clean, st.ModTime().UnixNano(), st.Size(), maxEdge)
	sum := sha256.Sum256([]byte(rawKey))
	key := hex.EncodeToString(sum[:])
	cachePath := filepath.Join(appdir.Cache(), "local-preview", key[:2], key+".jpg")

	if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
		writeLocalPreviewBytes(w, data, maxEdge, "hit", cacheCtrl, etag)
		return true
	}

	raw, err := os.ReadFile(clean)
	if err != nil {
		return false
	}
	// Fast path (#257): already-compressed small JPEG/WebP files within maxEdge
	// need no CPU decode/re-encode.
	if len(raw) <= 350<<10 {
		if cfg, fmtName, cErr := image.DecodeConfig(bytes.NewReader(raw)); cErr == nil &&
			(fmtName == "jpeg" || fmtName == "webp") &&
			cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= maxEdge && cfg.Height <= maxEdge {
			ct := "image/jpeg"
			if fmtName == "webp" {
				ct = "image/webp"
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", cacheCtrl)
			if etag != "" {
				w.Header().Set("ETag", etag)
			}
			w.Header().Set("X-Handraw-Preview-MaxEdge", strconv.Itoa(maxEdge))
			w.Header().Set("X-Handraw-Cache", "direct")
			_, _ = w.Write(raw)
			return true
		}
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return false
	}
	dstW, dstH := srcW, srcH
	if dstW > maxEdge || dstH > maxEdge {
		if dstW >= dstH {
			dstH = dstH * maxEdge / dstW
			dstW = maxEdge
		} else {
			dstW = dstW * maxEdge / dstH
			dstH = maxEdge
		}
		if dstW < 1 {
			dstW = 1
		}
		if dstH < 1 {
			dstH = 1
		}
	}

	var encoded bytes.Buffer
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	// BiLinear is ~5-6x faster than CatmullRom in pure Go while staying crisp for JPEG previews (#257).
	draw.BiLinear.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	if err := jpeg.Encode(&encoded, dst, &jpeg.Options{Quality: 82}); err != nil {
		return false
	}
	out := encoded.Bytes()
	if len(out) == 0 {
		return false
	}

	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err == nil {
		if tmpFile, tErr := os.CreateTemp(filepath.Dir(cachePath), ".preview-*.tmp"); tErr == nil {
			tmpPath := tmpFile.Name()
			_, wErr := tmpFile.Write(out)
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

	writeLocalPreviewBytes(w, out, maxEdge, "miss", cacheCtrl, etag)
	return true
}

func writeLocalPreviewBytes(w http.ResponseWriter, data []byte, maxEdge int, cacheStatus, cacheCtrl, etag string) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", cacheCtrl)
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	w.Header().Set("X-Handraw-Preview-MaxEdge", strconv.Itoa(maxEdge))
	w.Header().Set("X-Handraw-Cache", cacheStatus)
	_, _ = w.Write(data)
}
