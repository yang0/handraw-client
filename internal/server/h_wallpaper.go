package server

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/yang0/handraw-client/internal/settings"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxWallpaperExportDim  = 5120
	maxWallpaperExportSize = 64
)

type wallpaperMockupSlot struct {
	ID        string `json:"id"`
	Device    string `json:"device"` // pc | laptop | pad | phone | watch
	Label     string `json:"label"`
	ImagePath string `json:"imagePath"`
	RemoteURL string `json:"remoteUrl"`
}

type wallpaperMockupReq struct {
	SuiteID         string                `json:"suiteId"`
	Title           string                `json:"title"`
	Aspect          string                `json:"aspect"`          // 4:3 | 3:4 | 16:9
	Backdrop        string                `json:"backdrop"`        // auto | light | dark
	MasterImagePath string                `json:"masterImagePath"` // optional fallback
	FallbackPath    string                `json:"fallbackPath"`    // alias for masterImagePath
	Slots           []wallpaperMockupSlot `json:"slots"`
}

type wallpaperExportItem struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	ImagePath    string `json:"imagePath"`
	RemoteURL    string `json:"remoteUrl"`
	TargetWidth  int    `json:"targetWidth"`
	TargetHeight int    `json:"targetHeight"`
}

type wallpaperExportReq struct {
	SuiteName     string                `json:"suiteName"`
	Mode          string                `json:"mode"` // zip | pick_dir | downloads
	ExactResize   bool                  `json:"exactResize"`
	IncludeMockup bool                  `json:"includeMockup"`
	MockupPath    string                `json:"mockupPath"`
	AIMockupPath  string                `json:"aiMockupPath"`
	Reveal        bool                  `json:"reveal"`
	Items         []wallpaperExportItem `json:"items"`
}

type resolvedWallpaperSource struct {
	localPath string
	rawBytes  []byte
	ext       string
	isPreview bool
}

func sanitizeWallpaperPathSeg(raw, fallback string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '_', r == '-':
			b.WriteRune(r)
		case unicode.Is(unicode.Han, r):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._- ")
	// Collapse repeated underscores
	for strings.Contains(out, "__") {
		out = strings.ReplaceAll(out, "__", "_")
	}
	runes := []rune(out)
	if len(runes) > 48 {
		out = strings.Trim(string(runes[:48]), "._- ")
	}
	if out == "" {
		return fallback
	}
	return out
}

func sanitizeWallpaperFileStem(raw, fallback string) string {
	s := sanitizeSaveFileStem(raw)
	s = strings.ReplaceAll(s, "..", "_")
	s = strings.Trim(s, ". ")
	if s == "" {
		return fallback
	}
	return s
}

func normalizeWallpaperDevice(dev string) string {
	switch strings.ToLower(strings.TrimSpace(dev)) {
	case "pc", "desktop", "monitor", "pc_desktop", "ultrawide", "wide":
		return "pc"
	case "laptop", "macbook", "notebook":
		return "laptop"
	case "pad", "ipad", "tablet":
		return "pad"
	case "phone", "mobile", "iphone", "phone_lock", "phone_home":
		return "phone"
	case "watch", "smartwatch", "apple_watch":
		return "watch"
	default:
		return ""
	}
}

func isPreviewWallpaperPath(p string) bool {
	if p == "" {
		return false
	}
	base := strings.ToLower(filepath.Base(p))
	dirBase := strings.ToLower(filepath.Base(filepath.Dir(p)))
	if dirBase == ".thumbs" {
		return true
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return strings.HasSuffix(stem, "_preview")
}

// findLosslessSiblingPath checks whether a `.thumbs/` thumbnail or `*_preview.*`
// image has a full-resolution sibling in the parent run directory.
func (s *Server) findLosslessSiblingPath(previewPath string) string {
	dir := filepath.Dir(previewPath)
	base := filepath.Base(previewPath)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)

	parentDir := dir
	if strings.EqualFold(filepath.Base(dir), ".thumbs") {
		parentDir = filepath.Dir(dir)
	}
	lowerStem := strings.ToLower(stem)
	if strings.HasSuffix(lowerStem, "_preview") {
		stem = stem[:len(stem)-len("_preview")]
	}
	if stem == "" {
		return ""
	}

	candidates := []string{".png", ".webp", ".jpg", ".jpeg"}
	for _, cExt := range candidates {
		cand := filepath.Join(parentDir, stem+cExt)
		if strings.EqualFold(cand, previewPath) {
			continue
		}
		clean, _, status := s.validateAllowedLocalFile(cand)
		if status == http.StatusOK && isSafeRegisteredMediaExt(clean) && !isPreviewWallpaperPath(clean) {
			return clean
		}
	}
	return ""
}

func isWallpaperBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	// Explicit RFC1918 / ULA / link-local / loopback guards for defense-in-depth
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4[0] == 127: // 127.0.0.0/8
			return true
		case v4[0] == 10: // 10.0.0.0/8
			return true
		case v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31: // 172.16.0.0/12
			return true
		case v4[0] == 192 && v4[1] == 168: // 192.168.0.0/16
			return true
		case v4[0] == 169 && v4[1] == 254: // 169.254.0.0/16 (link-local / cloud metadata)
			return true
		case v4[0] == 0: // 0.0.0.0/8
			return true
		}
	} else if len(ip) == net.IPv6len {
		// fc00::/7 (ULA) and fe80::/10 (link-local)
		if (ip[0]&0xfe) == 0xfc || (ip[0] == 0xfe && (ip[1]&0xc0) == 0x80) {
			return true
		}
	}
	return false
}

func validateWallpaperRemoteURL(ctx context.Context, rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("无效的远端图片地址")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return fmt.Errorf("远端图片地址缺少主机名")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("出于安全限制，不允许访问本机或内网图片地址")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isWallpaperBlockedIP(ip) {
			return fmt.Errorf("出于安全限制，不允许访问本机或内网图片地址")
		}
		return nil
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(resolveCtx, host)
	if err != nil || len(ips) == 0 {
		return fmt.Errorf("无法解析远端图片主机：%s", host)
	}
	for _, ipa := range ips {
		if isWallpaperBlockedIP(ipa.IP) {
			return fmt.Errorf("出于安全限制，不允许访问解析到本机或内网的图片地址")
		}
	}
	return nil
}

func fetchSafeWallpaperRemoteBytes(ctx context.Context, rawURL string) ([]byte, error) {
	if err := validateWallpaperRemoteURL(ctx, rawURL); err != nil {
		return nil, err
	}
	client := newSafeExtractHTTPClient(6 * time.Second)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("重定向次数过多")
		}
		return validateWallpaperRemoteURL(req.Context(), req.URL.String())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("远端返回状态 %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 40<<20))
	if err != nil {
		return nil, err
	}
	if !isValidImageBytes(resp.Header.Get("Content-Type"), data) {
		return nil, fmt.Errorf("远端返回内容不是有效图片")
	}
	return data, nil
}

// resolveWallpaperSource resolves a wallpaper image path (and optional remoteUrl)
// enforcing allowed-root security and upgrading thumbnails/previews to lossless
// full-resolution originals whenever available.
func (s *Server) resolveWallpaperSource(ctx context.Context, rawPath, remoteURL string) (*resolvedWallpaperSource, int, error) {
	rawPath = strings.TrimSpace(rawPath)
	remoteURL = strings.TrimSpace(remoteURL)

	if rawPath == "" && remoteURL == "" {
		return nil, http.StatusBadRequest, bad("缺少图片路径")
	}

	var localFallback *resolvedWallpaperSource
	var localErr error
	localStatus := http.StatusNotFound

	if rawPath != "" {
		norm := normalizeLocalRef(rawPath)
		if strings.TrimSpace(norm) == "" {
			return nil, http.StatusBadRequest, bad("图片路径无效")
		}
		clean, _, status := s.validateAllowedLocalFile(norm)
		if status == http.StatusForbidden {
			return nil, http.StatusForbidden, &apiError{Status: http.StatusForbidden, Msg: "不允许访问受限目录之外的文件"}
		}
		if status == http.StatusOK {
			if !isSafeRegisteredMediaExt(clean) {
				return nil, http.StatusBadRequest, bad("仅支持图片文件")
			}
			// Lossless original guard: upgrade .thumbs/ or *_preview.webp to parent original
			if isPreviewWallpaperPath(clean) {
				if sibling := s.findLosslessSiblingPath(clean); sibling != "" {
					clean = sibling
				}
			}
			if !isPreviewWallpaperPath(clean) {
				return &resolvedWallpaperSource{
					localPath: clean,
					ext:       detectSourceImageExt(clean),
					isPreview: false,
				}, http.StatusOK, nil
			}
			localFallback = &resolvedWallpaperSource{
				localPath: clean,
				ext:       detectSourceImageExt(clean),
				isPreview: true,
			}
			localStatus = http.StatusOK
		} else {
			// Local path did not exist; if it was a preview path, still check parent sibling
			if isPreviewWallpaperPath(norm) {
				if sibling := s.findLosslessSiblingPath(norm); sibling != "" {
					return &resolvedWallpaperSource{
						localPath: sibling,
						ext:       detectSourceImageExt(sibling),
						isPreview: false,
					}, http.StatusOK, nil
				}
			}
			localStatus = http.StatusNotFound
			localErr = bad("本地图片文件不存在或已被移除")
		}
	}

	// If remoteUrl is a local reference (/files/local?p=...), check it safely first.
	if remoteURL != "" && strings.HasPrefix(remoteURL, "/files/local") {
		norm := normalizeLocalRef(remoteURL)
		clean, _, status := s.validateAllowedLocalFile(norm)
		if status == http.StatusForbidden {
			return nil, http.StatusForbidden, &apiError{Status: http.StatusForbidden, Msg: "不允许访问受限目录之外的文件"}
		}
		if status == http.StatusOK && isSafeRegisteredMediaExt(clean) {
			if isPreviewWallpaperPath(clean) {
				if sibling := s.findLosslessSiblingPath(clean); sibling != "" {
					clean = sibling
				}
			}
			return &resolvedWallpaperSource{
				localPath: clean,
				ext:       detectSourceImageExt(clean),
				isPreview: isPreviewWallpaperPath(clean),
			}, http.StatusOK, nil
		}
	}

	// Best-effort remote fetch if local is missing or preview-only (never fail offline if localFallback exists).
	if remoteURL != "" && (strings.HasPrefix(strings.ToLower(remoteURL), "http://") || strings.HasPrefix(strings.ToLower(remoteURL), "https://")) {
		if vErr := validateWallpaperRemoteURL(ctx, remoteURL); vErr != nil {
			if localFallback != nil {
				return localFallback, localStatus, nil
			}
			return nil, http.StatusForbidden, &apiError{Status: http.StatusForbidden, Msg: "出于安全限制，不允许访问本机或内网图片地址"}
		}
		fetchCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		data, err := fetchSafeWallpaperRemoteBytes(fetchCtx, remoteURL)
		cancel()
		if err == nil && len(data) > 0 {
			useRemote := true
			if localFallback != nil {
				// Only replace preview if remote actually decodes to >= preview dimensions
				if rCfg, _, rErr := image.DecodeConfig(bytes.NewReader(data)); rErr == nil {
					if lFile, lErr := os.Open(localFallback.localPath); lErr == nil {
						if lCfg, _, cErr := image.DecodeConfig(lFile); cErr == nil {
							if rCfg.Width*rCfg.Height < lCfg.Width*lCfg.Height {
								useRemote = false
							}
						}
						_ = lFile.Close()
					}
				}
			}
			if useRemote {
				ext := sniffImageExt(data)
				if ext == "" {
					ext = ".png"
				}
				return &resolvedWallpaperSource{
					rawBytes:  data,
					ext:       ext,
					isPreview: false,
				}, http.StatusOK, nil
			}
		}
	}

	if localFallback != nil {
		return localFallback, localStatus, nil
	}
	if localErr != nil {
		return nil, localStatus, localErr
	}
	return nil, http.StatusNotFound, bad("本地图片文件不存在或已被移除")
}

func (src *resolvedWallpaperSource) readBytes() ([]byte, error) {
	if len(src.rawBytes) > 0 {
		return src.rawBytes, nil
	}
	return os.ReadFile(src.localPath)
}

func (src *resolvedWallpaperSource) decodeImage() (image.Image, error) {
	data, err := src.readBytes()
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return img, nil
}

// centerCropAndScale crops src around its center to match dstW:dstH exactly,
// then scales to dstW x dstH using high-quality Catmull-Rom interpolation.
func centerCropAndScale(src image.Image, dstW, dstH int) *image.RGBA {
	if dstW < 1 {
		dstW = 1
	}
	if dstH < 1 {
		dstH = 1
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	}

	targetAspect := float64(dstW) / float64(dstH)
	srcAspect := float64(sw) / float64(sh)

	var cropRect image.Rectangle
	if srcAspect > targetAspect {
		cw := int(math.Round(float64(sh) * targetAspect))
		if cw < 1 {
			cw = 1
		}
		if cw > sw {
			cw = sw
		}
		x0 := sb.Min.X + (sw-cw)/2
		cropRect = image.Rect(x0, sb.Min.Y, x0+cw, sb.Max.Y)
	} else {
		ch := int(math.Round(float64(sw) / targetAspect))
		if ch < 1 {
			ch = 1
		}
		if ch > sh {
			ch = sh
		}
		y0 := sb.Min.Y + (sh-ch)/2
		cropRect = image.Rect(sb.Min.X, y0, sb.Max.X, y0+ch)
	}

	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, cropRect, xdraw.Src, nil)
	return dst
}

func clampWallpaperExportDims(w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if w <= maxWallpaperExportDim && h <= maxWallpaperExportDim {
		return w, h
	}
	scale := math.Min(float64(maxWallpaperExportDim)/float64(w), float64(maxWallpaperExportDim)/float64(h))
	nw := int(math.Round(float64(w) * scale))
	nh := int(math.Round(float64(h) * scale))
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	if nw > maxWallpaperExportDim {
		nw = maxWallpaperExportDim
	}
	if nh > maxWallpaperExportDim {
		nh = maxWallpaperExportDim
	}
	return nw, nh
}

// ============================================================================
// Studio Multi-Device Mockup Compositor (POST /api/wallpaper/mockup)
// ============================================================================

type studioPalette struct {
	topLeft   [3]float64
	botRight  [3]float64
	glowCol   [3]float64
	glowAlpha float64
	deskTop   [3]float64
	deskBot   [3]float64
	isDark    bool
}

func rgbToHSL(r, g, b float64) (h, s, l float64) {
	mx := math.Max(r, math.Max(g, b))
	mn := math.Min(r, math.Min(g, b))
	l = (mx + mn) / 2
	d := mx - mn
	if d < 1e-6 {
		return 0, 0, l
	}
	if l > 0.5 {
		s = d / (2 - mx - mn)
	} else {
		s = d / (mx + mn)
	}
	switch mx {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h /= 6
	return h, s, l
}

func hueToRGB(p, q, t float64) float64 {
	if t < 0 {
		t += 1
	}
	if t > 1 {
		t -= 1
	}
	if t < 1.0/6.0 {
		return p + (q-p)*6*t
	}
	if t < 0.5 {
		return q
	}
	if t < 2.0/3.0 {
		return p + (q-p)*(2.0/3.0-t)*6
	}
	return p
}

func hslToRGB255(h, s, l float64) [3]float64 {
	var r, g, b float64
	if s < 1e-6 {
		r, g, b = l, l, l
	} else {
		var q float64
		if l < 0.5 {
			q = l * (1 + s)
		} else {
			q = l + s - l*s
		}
		p := 2*l - q
		r = hueToRGB(p, q, h+1.0/3.0)
		g = hueToRGB(p, q, h)
		b = hueToRGB(p, q, h-1.0/3.0)
	}
	return [3]float64{r * 255, g * 255, b * 255}
}

func computeAutoStudioPalette(sample image.Image) studioPalette {
	if sample == nil {
		return lightStudioPalette()
	}
	b := sample.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return lightStudioPalette()
	}
	stepX := max(1, w/36)
	stepY := max(1, h/36)

	var sumR, sumG, sumB, sumW float64
	var lumSum, lumCnt float64
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			cr, cg, cb, ca := sample.At(x, y).RGBA()
			if ca < 0x4000 {
				continue
			}
			rf := float64(cr>>8) / 255.0
			gf := float64(cg>>8) / 255.0
			bf := float64(cb>>8) / 255.0
			_, sat, lum := rgbToHSL(rf, gf, bf)
			lumSum += lum
			lumCnt++
			// Weight mid-luminance & moderate saturation pixels so dominant theme hue shines cleanly
			wt := 0.25 + sat*1.4
			if lum < 0.08 || lum > 0.94 {
				wt *= 0.25
			}
			sumR += rf * wt
			sumG += gf * wt
			sumB += bf * wt
			sumW += wt
		}
	}
	if sumW < 1e-6 || lumCnt < 1 {
		return lightStudioPalette()
	}
	avgR, avgG, avgB := sumR/sumW, sumG/sumW, sumB/sumW
	avgLum := lumSum / lumCnt
	hue, sat, _ := rgbToHSL(avgR, avgG, avgB)

	bgSat := math.Max(0.08, math.Min(0.24, sat*0.36+0.06))
	// For very bright/high-key wallpapers, use a soft deep slate tinted with the artwork hue so screens pop;
	// for normal and dark wallpapers, use a soft luminous tinted studio backdrop.
	if avgLum > 0.78 {
		return studioPalette{
			topLeft:   hslToRGB255(hue, math.Min(0.22, bgSat), 0.21),
			botRight:  hslToRGB255(hue, math.Min(0.24, bgSat), 0.12),
			glowCol:   hslToRGB255(hue, math.Min(0.32, bgSat+0.08), 0.34),
			glowAlpha: 0.32,
			deskTop:   hslToRGB255(hue, math.Min(0.18, bgSat), 0.16),
			deskBot:   hslToRGB255(hue, math.Min(0.20, bgSat), 0.10),
			isDark:    true,
		}
	}
	return studioPalette{
		topLeft:   hslToRGB255(hue, bgSat*0.85, 0.935),
		botRight:  hslToRGB255(hue, bgSat*1.05, 0.855),
		glowCol:   hslToRGB255(hue, bgSat*0.45, 0.985),
		glowAlpha: 0.45,
		deskTop:   hslToRGB255(hue, bgSat*0.95, 0.895),
		deskBot:   hslToRGB255(hue, bgSat*1.10, 0.825),
		isDark:    false,
	}
}

func lightStudioPalette() studioPalette {
	// Warm studio neutral gradient: #f5f0e8 -> #e6dccf
	return studioPalette{
		topLeft:   [3]float64{245, 240, 232},
		botRight:  [3]float64{230, 220, 207},
		glowCol:   [3]float64{255, 252, 247},
		glowAlpha: 0.48,
		deskTop:   [3]float64{237, 229, 218},
		deskBot:   [3]float64{222, 211, 196},
		isDark:    false,
	}
}

func darkStudioPalette() studioPalette {
	// Deep studio slate gradient: #1e2128 -> #0f1116
	return studioPalette{
		topLeft:   [3]float64{30, 33, 40},
		botRight:  [3]float64{15, 17, 22},
		glowCol:   [3]float64{62, 70, 92},
		glowAlpha: 0.36,
		deskTop:   [3]float64{24, 27, 34},
		deskBot:   [3]float64{12, 14, 18},
		isDark:    true,
	}
}

func renderStudioBackdrop(dst *image.RGBA, pal studioPalette, deskRatio float64) {
	w := dst.Bounds().Dx()
	h := dst.Bounds().Dy()
	wf := float64(w)
	hf := float64(h)
	glowCX := wf * 0.50
	glowCY := hf * 0.36
	glowRX := wf * 0.58
	glowRY := hf * 0.48
	deskY := hf * deskRatio

	for y := 0; y < h; y++ {
		yf := float64(y)
		vy := yf / hf
		// Subtle studio desk surface transition
		deskMix := clamp01((yf - (deskY - hf*0.03)) / (hf * 0.06))
		deskMix = deskMix * deskMix * (3 - 2*deskMix)
		deskT := clamp01((yf - deskY) / math.Max(1, hf-deskY))

		rowOff := y * dst.Stride
		for x := 0; x < w; x++ {
			xf := float64(x)
			vx := xf / wf
			diag := clamp01(vx*0.42 + vy*0.58)

			r := pal.topLeft[0] + (pal.botRight[0]-pal.topLeft[0])*diag
			g := pal.topLeft[1] + (pal.botRight[1]-pal.topLeft[1])*diag
			b := pal.topLeft[2] + (pal.botRight[2]-pal.topLeft[2])*diag

			// Soft overhead studio spotlight radial glow
			gx := (xf - glowCX) / glowRX
			gy := (yf - glowCY) / glowRY
			gd2 := gx*gx + gy*gy
			if gd2 < 1.0 {
				gw := (1.0 - gd2)
				gw = gw * gw * pal.glowAlpha
				r = r*(1-gw) + pal.glowCol[0]*gw
				g = g*(1-gw) + pal.glowCol[1]*gw
				b = b*(1-gw) + pal.glowCol[2]*gw
			}

			// Subtle studio tabletop horizon plane
			if deskMix > 0 {
				dr := pal.deskTop[0] + (pal.deskBot[0]-pal.deskTop[0])*deskT
				dg := pal.deskTop[1] + (pal.deskBot[1]-pal.deskTop[1])*deskT
				db := pal.deskTop[2] + (pal.deskBot[2]-pal.deskTop[2])*deskT
				// Very gentle horizontal center sheen on tabletop
				sheen := math.Exp(-math.Pow((vx-0.5)*2.3, 2)) * 5.0
				if pal.isDark {
					sheen *= 0.65
				}
				dr += sheen
				dg += sheen
				db += sheen
				r = r*(1-deskMix) + dr*deskMix
				g = g*(1-deskMix) + dg*deskMix
				b = b*(1-deskMix) + db*deskMix
			}

			// Subtle edge vignette for studio depth
			ex := (vx - 0.5) * 2
			ey := (vy - 0.5) * 2
			vig := clamp01((ex*ex + ey*ey - 0.55) * 0.14)
			if vig > 0 {
				r *= (1 - vig)
				g *= (1 - vig)
				b *= (1 - vig)
			}

			i := rowOff + x*4
			dst.Pix[i+0] = clampByte(r)
			dst.Pix[i+1] = clampByte(g)
			dst.Pix[i+2] = clampByte(b)
			dst.Pix[i+3] = 255
		}
	}
}

func clamp01(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func sdfRoundedRect(px, py, cx, cy, hx, hy, r float64) float64 {
	if r < 0 {
		r = 0
	}
	maxR := math.Min(hx, hy)
	if r > maxR {
		r = maxR
	}
	dx := math.Abs(px-cx) - (hx - r)
	dy := math.Abs(py-cy) - (hy - r)
	ox := math.Max(dx, 0)
	oy := math.Max(dy, 0)
	return math.Hypot(ox, oy) + math.Min(math.Max(dx, dy), 0) - r
}

func sdfSegment(px, py, ax, ay, bx, by float64) float64 {
	pax, pay := px-ax, py-ay
	bax, bay := bx-ax, by-ay
	denom := bax*bax + bay*bay
	if denom < 1e-9 {
		return math.Hypot(pax, pay)
	}
	h := clamp01((pax*bax + pay*bay) / denom)
	return math.Hypot(pax-bax*h, pay-bay*h)
}

func blendOpaque(dst *image.RGBA, x, y int, r, g, b, a float64) {
	if a <= 0.001 {
		return
	}
	if !image.Pt(x, y).In(dst.Bounds()) {
		return
	}
	i := dst.PixOffset(x, y)
	if a >= 0.999 {
		dst.Pix[i+0] = clampByte(r)
		dst.Pix[i+1] = clampByte(g)
		dst.Pix[i+2] = clampByte(b)
		dst.Pix[i+3] = 255
		return
	}
	inv := 1.0 - a
	dst.Pix[i+0] = clampByte(r*a + float64(dst.Pix[i+0])*inv)
	dst.Pix[i+1] = clampByte(g*a + float64(dst.Pix[i+1])*inv)
	dst.Pix[i+2] = clampByte(b*a + float64(dst.Pix[i+2])*inv)
	dst.Pix[i+3] = 255
}

func drawSoftShadow(dst *image.RGBA, x, y, w, h, r, dx, dy, blur, opacity float64, isDark bool) {
	if blur <= 0.5 || opacity <= 0 {
		return
	}
	cx := x + w*0.5 + dx
	cy := y + h*0.5 + dy
	hx := w * 0.5
	hy := h * 0.5
	pad := blur * 2.6

	minX := max(dst.Bounds().Min.X, int(math.Floor(cx-hx-pad)))
	maxX := min(dst.Bounds().Max.X, int(math.Ceil(cx+hx+pad)))
	minY := max(dst.Bounds().Min.Y, int(math.Floor(cy-hy-pad)))
	maxY := min(dst.Bounds().Max.Y, int(math.Ceil(cy+hy+pad)))

	sr, sg, sb := 18.0, 20.0, 28.0
	if isDark {
		sr, sg, sb = 3.0, 4.0, 7.0
	}
	invBlur := 1.0 / blur

	for py := minY; py < maxY; py++ {
		pyf := float64(py) + 0.5
		rowOff := py * dst.Stride
		for px := minX; px < maxX; px++ {
			pxf := float64(px) + 0.5
			d := sdfRoundedRect(pxf, pyf, cx, cy, hx, hy, r)
			var cov float64
			if d <= 0 {
				// Smooth interior saturation
				cov = 1.0
			} else {
				t := d * invBlur
				if t > 2.6 {
					continue
				}
				cov = math.Exp(-t * t * 1.45)
			}
			a := cov * opacity
			if a <= 0.002 {
				continue
			}
			i := rowOff + px*4
			inv := 1.0 - a
			dst.Pix[i+0] = clampByte(sr*a + float64(dst.Pix[i+0])*inv)
			dst.Pix[i+1] = clampByte(sg*a + float64(dst.Pix[i+1])*inv)
			dst.Pix[i+2] = clampByte(sb*a + float64(dst.Pix[i+2])*inv)
			dst.Pix[i+3] = 255
		}
	}
}

func drawDeviceShadow(dst *image.RGBA, x, y, w, h, r, scale float64, isDark bool) {
	// Two-stage studio shadow: wide ambient falloff + tight contact occlusion
	a1, a2 := 0.16, 0.24
	if isDark {
		a1, a2 = 0.42, 0.50
	}
	drawSoftShadow(dst, x, y, w, h, r, 0, 24*scale, 36*scale, a1, isDark)
	drawSoftShadow(dst, x+w*0.02, y+h*0.02, w*0.96, h*0.96, r, 0, 9*scale, 13*scale, a2, isDark)
}

func fillRoundedRect(dst *image.RGBA, x, y, w, h, r float64, col color.NRGBA) {
	fillRoundedRectVGrad(dst, x, y, w, h, r, col, col)
}

func fillRoundedRectVGrad(dst *image.RGBA, x, y, w, h, r float64, topCol, botCol color.NRGBA) {
	cx := x + w*0.5
	cy := y + h*0.5
	hx := w * 0.5
	hy := h * 0.5

	minX := max(dst.Bounds().Min.X, int(math.Floor(x-1.5)))
	maxX := min(dst.Bounds().Max.X, int(math.Ceil(x+w+1.5)))
	minY := max(dst.Bounds().Min.Y, int(math.Floor(y-1.5)))
	maxY := min(dst.Bounds().Max.Y, int(math.Ceil(y+h+1.5)))

	tr, tg, tb, ta := float64(topCol.R), float64(topCol.G), float64(topCol.B), float64(topCol.A)/255.0
	br, bg, bb, ba := float64(botCol.R), float64(botCol.G), float64(botCol.B), float64(botCol.A)/255.0
	invH := 1.0 / math.Max(1.0, h)

	for py := minY; py < maxY; py++ {
		pyf := float64(py) + 0.5
		t := clamp01((pyf - y) * invH)
		cr := tr + (br-tr)*t
		cg := tg + (bg-tg)*t
		cb := tb + (bb-tb)*t
		ca := ta + (ba-ta)*t
		rowOff := py * dst.Stride
		for px := minX; px < maxX; px++ {
			d := sdfRoundedRect(float64(px)+0.5, pyf, cx, cy, hx, hy, r)
			cov := clamp01(0.5 - d)
			if cov <= 0 {
				continue
			}
			a := cov * ca
			if a <= 0.001 {
				continue
			}
			i := rowOff + px*4
			if a >= 0.999 {
				dst.Pix[i+0] = clampByte(cr)
				dst.Pix[i+1] = clampByte(cg)
				dst.Pix[i+2] = clampByte(cb)
				dst.Pix[i+3] = 255
			} else {
				inv := 1.0 - a
				dst.Pix[i+0] = clampByte(cr*a + float64(dst.Pix[i+0])*inv)
				dst.Pix[i+1] = clampByte(cg*a + float64(dst.Pix[i+1])*inv)
				dst.Pix[i+2] = clampByte(cb*a + float64(dst.Pix[i+2])*inv)
				dst.Pix[i+3] = 255
			}
		}
	}
}

func fillRoundedRectHGrad(dst *image.RGBA, x, y, w, h, r float64, leftCol, midCol, rightCol color.NRGBA) {
	cx := x + w*0.5
	cy := y + h*0.5
	hx := w * 0.5
	hy := h * 0.5

	minX := max(dst.Bounds().Min.X, int(math.Floor(x-1.5)))
	maxX := min(dst.Bounds().Max.X, int(math.Ceil(x+w+1.5)))
	minY := max(dst.Bounds().Min.Y, int(math.Floor(y-1.5)))
	maxY := min(dst.Bounds().Max.Y, int(math.Ceil(y+h+1.5)))
	invW := 1.0 / math.Max(1.0, w)

	for py := minY; py < maxY; py++ {
		pyf := float64(py) + 0.5
		rowOff := py * dst.Stride
		for px := minX; px < maxX; px++ {
			pxf := float64(px) + 0.5
			d := sdfRoundedRect(pxf, pyf, cx, cy, hx, hy, r)
			cov := clamp01(0.5 - d)
			if cov <= 0 {
				continue
			}
			t := clamp01((pxf - x) * invW)
			var cr, cg, cb, ca float64
			if t < 0.5 {
				u := t * 2
				cr = float64(leftCol.R)*(1-u) + float64(midCol.R)*u
				cg = float64(leftCol.G)*(1-u) + float64(midCol.G)*u
				cb = float64(leftCol.B)*(1-u) + float64(midCol.B)*u
				ca = (float64(leftCol.A)*(1-u) + float64(midCol.A)*u) / 255.0
			} else {
				u := (t - 0.5) * 2
				cr = float64(midCol.R)*(1-u) + float64(rightCol.R)*u
				cg = float64(midCol.G)*(1-u) + float64(rightCol.G)*u
				cb = float64(midCol.B)*(1-u) + float64(rightCol.B)*u
				ca = (float64(midCol.A)*(1-u) + float64(rightCol.A)*u) / 255.0
			}
			a := cov * ca
			i := rowOff + px*4
			inv := 1.0 - a
			dst.Pix[i+0] = clampByte(cr*a + float64(dst.Pix[i+0])*inv)
			dst.Pix[i+1] = clampByte(cg*a + float64(dst.Pix[i+1])*inv)
			dst.Pix[i+2] = clampByte(cb*a + float64(dst.Pix[i+2])*inv)
			dst.Pix[i+3] = 255
		}
	}
}

func strokeRoundedRect(dst *image.RGBA, x, y, w, h, r, thickness float64, col color.NRGBA) {
	cx := x + w*0.5
	cy := y + h*0.5
	hx := w * 0.5
	hy := h * 0.5
	halfT := thickness * 0.5

	minX := max(dst.Bounds().Min.X, int(math.Floor(x-halfT-1.5)))
	maxX := min(dst.Bounds().Max.X, int(math.Ceil(x+w+halfT+1.5)))
	minY := max(dst.Bounds().Min.Y, int(math.Floor(y-halfT-1.5)))
	maxY := min(dst.Bounds().Max.Y, int(math.Ceil(y+h+halfT+1.5)))

	cr, cg, cb, ca := float64(col.R), float64(col.G), float64(col.B), float64(col.A)/255.0
	for py := minY; py < maxY; py++ {
		pyf := float64(py) + 0.5
		rowOff := py * dst.Stride
		for px := minX; px < maxX; px++ {
			d := math.Abs(sdfRoundedRect(float64(px)+0.5, pyf, cx, cy, hx, hy, r)) - halfT
			cov := clamp01(0.5 - d)
			if cov <= 0 {
				continue
			}
			a := cov * ca
			i := rowOff + px*4
			inv := 1.0 - a
			dst.Pix[i+0] = clampByte(cr*a + float64(dst.Pix[i+0])*inv)
			dst.Pix[i+1] = clampByte(cg*a + float64(dst.Pix[i+1])*inv)
			dst.Pix[i+2] = clampByte(cb*a + float64(dst.Pix[i+2])*inv)
			dst.Pix[i+3] = 255
		}
	}
}

func fillCircle(dst *image.RGBA, cx, cy, radius float64, col color.NRGBA) {
	minX := max(dst.Bounds().Min.X, int(math.Floor(cx-radius-1.5)))
	maxX := min(dst.Bounds().Max.X, int(math.Ceil(cx+radius+1.5)))
	minY := max(dst.Bounds().Min.Y, int(math.Floor(cy-radius-1.5)))
	maxY := min(dst.Bounds().Max.Y, int(math.Ceil(cy+radius+1.5)))

	cr, cg, cb, ca := float64(col.R), float64(col.G), float64(col.B), float64(col.A)/255.0
	for py := minY; py < maxY; py++ {
		pyf := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			d := math.Hypot(float64(px)+0.5-cx, pyf-cy) - radius
			cov := clamp01(0.5 - d)
			if cov <= 0 {
				continue
			}
			blendOpaque(dst, px, py, cr, cg, cb, cov*ca)
		}
	}
}

func drawTrapezoidHGrad(dst *image.RGBA, cx, topY, h, topW, botW float64, leftCol, midCol, rightCol color.NRGBA, topShadow float64) {
	maxW := math.Max(topW, botW)
	minX := max(dst.Bounds().Min.X, int(math.Floor(cx-maxW*0.5-1.5)))
	maxX := min(dst.Bounds().Max.X, int(math.Ceil(cx+maxW*0.5+1.5)))
	minY := max(dst.Bounds().Min.Y, int(math.Floor(topY-1.5)))
	maxY := min(dst.Bounds().Max.Y, int(math.Ceil(topY+h+1.5)))
	invH := 1.0 / math.Max(1.0, h)

	for py := minY; py < maxY; py++ {
		pyf := float64(py) + 0.5
		vCov := clamp01(pyf-topY+0.5) * clamp01(topY+h-pyf+0.5)
		if vCov <= 0 {
			continue
		}
		vy := clamp01((pyf - topY) * invH)
		curW := topW + (botW-topW)*vy
		halfW := curW * 0.5
		// Subtle under-chin occlusion shadow at top of monitor neck
		shade := 1.0 - topShadow*math.Exp(-vy*5.2)
		rowOff := py * dst.Stride
		for px := minX; px < maxX; px++ {
			pxf := float64(px) + 0.5
			dx := math.Abs(pxf - cx)
			hCov := clamp01(halfW - dx + 0.5)
			if hCov <= 0 {
				continue
			}
			t := clamp01((pxf - (cx - halfW)) / math.Max(1.0, curW))
			var cr, cg, cb float64
			if t < 0.5 {
				u := t * 2
				cr = float64(leftCol.R)*(1-u) + float64(midCol.R)*u
				cg = float64(leftCol.G)*(1-u) + float64(midCol.G)*u
				cb = float64(leftCol.B)*(1-u) + float64(midCol.B)*u
			} else {
				u := (t - 0.5) * 2
				cr = float64(midCol.R)*(1-u) + float64(rightCol.R)*u
				cg = float64(midCol.G)*(1-u) + float64(rightCol.G)*u
				cb = float64(midCol.B)*(1-u) + float64(rightCol.B)*u
			}
			cr *= shade
			cg *= shade
			cb *= shade
			a := vCov * hCov
			i := rowOff + px*4
			inv := 1.0 - a
			dst.Pix[i+0] = clampByte(cr*a + float64(dst.Pix[i+0])*inv)
			dst.Pix[i+1] = clampByte(cg*a + float64(dst.Pix[i+1])*inv)
			dst.Pix[i+2] = clampByte(cb*a + float64(dst.Pix[i+2])*inv)
			dst.Pix[i+3] = 255
		}
	}
}

func drawScreenWallpaper(dst *image.RGBA, wall image.Image, x, y, w, h, r float64, isDark bool) {
	sw := int(math.Round(w))
	sh := int(math.Round(h))
	if sw < 2 || sh < 2 {
		return
	}
	if wall == nil {
		// Tasteful frosted placeholder screen tint when slot has no image
		topC := color.NRGBA{232, 229, 224, 255}
		botC := color.NRGBA{210, 206, 200, 255}
		if isDark {
			topC = color.NRGBA{44, 48, 58, 255}
			botC = color.NRGBA{28, 31, 38, 255}
		}
		fillRoundedRectVGrad(dst, x, y, w, h, r, topC, botC)
		return
	}

	scaled := centerCropAndScale(wall, sw, sh)
	cx := x + w*0.5
	cy := y + h*0.5
	hx := w * 0.5
	hy := h * 0.5
	ix0 := int(math.Round(x))
	iy0 := int(math.Round(y))

	minX := max(dst.Bounds().Min.X, ix0-1)
	maxX := min(dst.Bounds().Max.X, ix0+sw+1)
	minY := max(dst.Bounds().Min.Y, iy0-1)
	maxY := min(dst.Bounds().Max.Y, iy0+sh+1)

	for py := minY; py < maxY; py++ {
		sy := py - iy0
		if sy < 0 {
			sy = 0
		} else if sy >= sh {
			sy = sh - 1
		}
		pyf := float64(py) + 0.5
		vy := (pyf - y) / h
		dstRow := py * dst.Stride
		srcRow := sy * scaled.Stride
		for px := minX; px < maxX; px++ {
			d := sdfRoundedRect(float64(px)+0.5, pyf, cx, cy, hx, hy, r)
			cov := clamp01(0.5 - d)
			if cov <= 0 {
				continue
			}
			sx := px - ix0
			if sx < 0 {
				sx = 0
			} else if sx >= sw {
				sx = sw - 1
			}
			si := srcRow + sx*4
			sr := float64(scaled.Pix[si+0])
			sg := float64(scaled.Pix[si+1])
			sb := float64(scaled.Pix[si+2])

			// Ultra-subtle top-left glass sheen (max 3.5% white) preserving 100% crisp wallpaper fidelity
			vx := (float64(px) + 0.5 - x) / w
			gloss := clamp01(1.0 - (vx*1.15 + vy*1.45))
			if gloss > 0 {
				ga := gloss * gloss * 0.038
				sr = sr*(1-ga) + 255*ga
				sg = sg*(1-ga) + 255*ga
				sb = sb*(1-ga) + 255*ga
			}

			di := dstRow + px*4
			if cov >= 0.999 {
				dst.Pix[di+0] = clampByte(sr)
				dst.Pix[di+1] = clampByte(sg)
				dst.Pix[di+2] = clampByte(sb)
				dst.Pix[di+3] = 255
			} else {
				inv := 1.0 - cov
				dst.Pix[di+0] = clampByte(sr*cov + float64(dst.Pix[di+0])*inv)
				dst.Pix[di+1] = clampByte(sg*cov + float64(dst.Pix[di+1])*inv)
				dst.Pix[di+2] = clampByte(sb*cov + float64(dst.Pix[di+2])*inv)
				dst.Pix[di+3] = 255
			}
		}
	}
}

// drawLockScreenClock draws a crisp, minimalist geometric "09:41" lock-screen time indicator
// using pure analytical SDF strokes (no blurry bitmap fonts).
func drawLockScreenClock(dst *image.RGBA, cx, topY, digitH float64) {
	digitW := digitH * 0.56
	gap := digitH * 0.16
	colonW := digitH * 0.22
	strokeR := math.Max(1.6, digitH*0.068)

	totalW := digitW*4 + gap*3 + colonW
	startX := cx - totalW*0.5

	// Positions for 0, 9, :, 4, 1
	x0 := startX
	x1 := x0 + digitW + gap
	xCol := x1 + digitW + gap*0.65
	x2 := xCol + colonW + gap*0.35
	x3 := x2 + digitW + gap

	digitDist := func(px, py float64) float64 {
		best := 1e9
		// '0': clean rounded stadium ring
		{
			dcx := x0 + digitW*0.5
			dcy := topY + digitH*0.5
			d := math.Abs(sdfRoundedRect(px, py, dcx, dcy, digitW*0.44, digitH*0.46, digitW*0.42))
			if d < best {
				best = d
			}
		}
		// '9': top loop + right stem + bottom curved tail
		{
			loopR := digitW * 0.42
			lcx := x1 + digitW*0.5
			lcy := topY + loopR + digitH*0.04
			dLoop := math.Abs(math.Hypot(px-lcx, py-lcy) - loopR)
			if dLoop < best {
				best = dLoop
			}
			// Right vertical stem descending to bottom curve
			rx := lcx + loopR
			dStem := sdfSegment(px, py, rx, lcy, rx, topY+digitH*0.66)
			if dStem < best {
				best = dStem
			}
			dTail1 := sdfSegment(px, py, rx, topY+digitH*0.66, lcx+loopR*0.25, topY+digitH*0.92)
			if dTail1 < best {
				best = dTail1
			}
			dTail2 := sdfSegment(px, py, lcx+loopR*0.25, topY+digitH*0.92, lcx-loopR*0.55, topY+digitH*0.92)
			if dTail2 < best {
				best = dTail2
			}
		}
		// ':' two crisp dots
		{
			ccx := xCol + colonW*0.5
			d1 := math.Hypot(px-ccx, py-(topY+digitH*0.34)) - strokeR*0.35
			d2 := math.Hypot(px-ccx, py-(topY+digitH*0.68)) - strokeR*0.35
			if d1 < best {
				best = d1
			}
			if d2 < best {
				best = d2
			}
		}
		// '4': clean modern geometric 4
		{
			leftX := x2 + digitW*0.08
			rightX := x2 + digitW*0.76
			farRightX := x2 + digitW*0.95
			midY := topY + digitH*0.64
			dVert := sdfSegment(px, py, rightX, topY+digitH*0.06, rightX, topY+digitH*0.94)
			dDiag := sdfSegment(px, py, rightX, topY+digitH*0.06, leftX, midY)
			dBar := sdfSegment(px, py, leftX, midY, farRightX, midY)
			for _, d := range []float64{dVert, dDiag, dBar} {
				if d < best {
					best = d
				}
			}
		}
		// '1': sleek vertical stem with subtle top flag
		{
			stemX := x3 + digitW*0.52
			dVert := sdfSegment(px, py, stemX, topY+digitH*0.06, stemX, topY+digitH*0.94)
			dFlag := sdfSegment(px, py, stemX, topY+digitH*0.06, x3+digitW*0.22, topY+digitH*0.24)
			if dVert < best {
				best = dVert
			}
			if dFlag < best {
				best = dFlag
			}
		}
		return best - strokeR
	}

	pad := strokeR + 7.0
	minX := max(dst.Bounds().Min.X, int(math.Floor(startX-pad)))
	maxX := min(dst.Bounds().Max.X, int(math.Ceil(startX+totalW+pad)))
	minY := max(dst.Bounds().Min.Y, int(math.Floor(topY-pad)))
	maxY := min(dst.Bounds().Max.Y, int(math.Ceil(topY+digitH+pad)))

	// Subtle translucent shadow pass first for readability on light wallpapers
	for py := minY; py < maxY; py++ {
		pyf := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			pxf := float64(px) + 0.5
			ds := digitDist(pxf, pyf-1.8)
			if ds < 5.0 {
				var shCov float64
				if ds <= 0 {
					shCov = 1.0
				} else {
					t := ds / 2.6
					shCov = math.Exp(-t * t * 1.4)
				}
				blendOpaque(dst, px, py, 10, 12, 18, shCov*0.28)
			}
			d := digitDist(pxf, pyf)
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendOpaque(dst, px, py, 255, 255, 255, cov*0.94)
			}
		}
	}
}

// ============================================================================
// Hardware Device Renderers (PC Monitor, Laptop, Pad, Phone, Smartwatch)
// ============================================================================

type devicePlacement struct {
	kind         string // pc | laptop | pad | phone | phone2 | watch
	cx, cy       float64
	screenW      float64
	screenH      float64
	zOrder       int
	isHomeScreen bool
}

func renderPCMonitor(dst *image.RGBA, p devicePlacement, wall image.Image, isDark bool) {
	bezel := math.Max(12, p.screenW*0.017)
	chinH := math.Max(30, p.screenH*0.072)
	bodyW := p.screenW + bezel*2
	bodyH := p.screenH + bezel + chinH
	bodyX := p.cx - bodyW*0.5
	bodyY := p.cy - bodyH*0.5
	bodyR := math.Max(14, bodyW*0.018)

	// Stand geometry
	neckTopW := bodyW * 0.145
	neckBotW := bodyW * 0.185
	neckH := p.screenH * 0.255
	neckTopY := bodyY + bodyH - 4

	baseW := bodyW * 0.30
	baseH := math.Max(14, p.screenH*0.032)
	baseX := p.cx - baseW*0.5
	baseY := neckTopY + neckH - baseH*0.35

	// Contact shadows for stand base and monitor panel
	drawSoftShadow(dst, baseX-6, baseY+4, baseW+12, baseH+8, baseH*0.5, 0, 8, 18, 0.28, isDark)
	drawDeviceShadow(dst, bodyX, bodyY, bodyW, bodyH, bodyR, 1.1, isDark)

	// Aluminum stand foot base
	fillRoundedRectVGrad(dst, baseX, baseY, baseW, baseH, baseH*0.42,
		color.NRGBA{218, 222, 229, 255}, color.NRGBA{156, 162, 172, 255})
	strokeRoundedRect(dst, baseX+1, baseY+1, baseW-2, baseH-2, baseH*0.40, 1.2, color.NRGBA{248, 250, 255, 110})

	// Tapered brushed-aluminum neck
	drawTrapezoidHGrad(dst, p.cx, neckTopY, neckH, neckTopW, neckBotW,
		color.NRGBA{158, 163, 173, 255},
		color.NRGBA{224, 228, 235, 255},
		color.NRGBA{152, 158, 168, 255}, 0.36)

	// Monitor outer aluminum rim + dark display housing
	fillRoundedRectVGrad(dst, bodyX-2, bodyY-2, bodyW+4, bodyH+4, bodyR+2,
		color.NRGBA{210, 214, 222, 255}, color.NRGBA{134, 140, 150, 255})
	fillRoundedRectVGrad(dst, bodyX, bodyY, bodyW, bodyH, bodyR,
		color.NRGBA{22, 24, 29, 255}, color.NRGBA{14, 16, 20, 255})

	// Sleek brushed-aluminum bottom chin strip
	chinY := bodyY + bezel + p.screenH + 3
	chinStripH := bodyH - (bezel + p.screenH + 3)
	fillRoundedRectVGrad(dst, bodyX+1, chinY, bodyW-2, chinStripH, bodyR*0.75,
		color.NRGBA{214, 218, 226, 255}, color.NRGBA{186, 192, 202, 255})
	// Cover top corners of chin strip so junction with black bezel is crisp
	fillRoundedRect(dst, bodyX+1, chinY, bodyW-2, math.Min(10, chinStripH*0.45), 0, color.NRGBA{212, 216, 224, 255})
	// Minimalist centered chin logo accent dot
	fillCircle(dst, p.cx, chinY+chinStripH*0.52, math.Max(3.2, chinStripH*0.11), color.NRGBA{110, 116, 128, 185})

	// Screen wallpaper inside thin dark bezel
	scrX := bodyX + bezel
	scrY := bodyY + bezel
	drawScreenWallpaper(dst, wall, scrX, scrY, p.screenW, p.screenH, math.Max(4, bodyR*0.32), isDark)

	// Crisp outer rim highlight
	strokeRoundedRect(dst, bodyX-1.5, bodyY-1.5, bodyW+3, bodyH+3, bodyR+1.5, 1.3, color.NRGBA{255, 255, 255, 65})
}

func renderLaptop(dst *image.RGBA, p devicePlacement, wall image.Image, isDark bool) {
	bezel := math.Max(11, p.screenW*0.022)
	botBezel := bezel * 1.35
	lidW := p.screenW + bezel*2
	lidH := p.screenH + bezel + botBezel
	lidX := p.cx - lidW*0.5
	lidY := p.cy - lidH*0.5
	lidR := math.Max(14, lidW*0.026)

	deckW := lidW * 1.18
	deckH := math.Max(18, lidH*0.056)
	deckX := p.cx - deckW*0.5
	deckY := lidY + lidH - 2

	// Grounding shadow under base deck + soft shadow behind display lid
	drawSoftShadow(dst, deckX-4, deckY+3, deckW+8, deckH+4, deckH*0.5, 0, 10, 22, 0.30, isDark)
	drawDeviceShadow(dst, lidX, lidY, lidW, lidH, lidR, 0.92, isDark)

	// Anodized space-gray outer lid shell
	fillRoundedRectVGrad(dst, lidX-2.5, lidY-2.5, lidW+5, lidH+5, lidR+2,
		color.NRGBA{196, 200, 208, 255}, color.NRGBA{122, 127, 136, 255})
	// Glossy black display bezel
	fillRoundedRectVGrad(dst, lidX, lidY, lidW, lidH, lidR,
		color.NRGBA{18, 20, 24, 255}, color.NRGBA{12, 13, 17, 255})

	// Wallpaper screen
	scrX := lidX + bezel
	scrY := lidY + bezel
	scrR := math.Max(5, lidR*0.38)
	drawScreenWallpaper(dst, wall, scrX, scrY, p.screenW, p.screenH, scrR, isDark)

	// Subtle MacBook top camera notch pill
	notchW := p.screenW * 0.13
	notchH := math.Max(10, p.screenH*0.036)
	fillRoundedRect(dst, p.cx-notchW*0.5, scrY-2, notchW, notchH+2, notchH*0.42, color.NRGBA{15, 16, 20, 255})
	fillCircle(dst, p.cx, scrY+notchH*0.46, math.Max(2.0, notchH*0.18), color.NRGBA{42, 52, 68, 220})

	// Tapered metallic aluminum base deck
	fillRoundedRectHGrad(dst, deckX, deckY, deckW, deckH, deckH*0.32,
		color.NRGBA{154, 159, 168, 255},
		color.NRGBA{226, 230, 237, 255},
		color.NRGBA{154, 159, 168, 255})
	// Subtle dark underside bevel
	fillRoundedRect(dst, deckX+deckW*0.03, deckY+deckH*0.64, deckW*0.94, deckH*0.36, deckH*0.28, color.NRGBA{96, 101, 110, 150})
	// Top lip specular highlight line
	fillRoundedRect(dst, deckX+4, deckY+0.5, deckW-8, 1.8, 0.9, color.NRGBA{255, 255, 255, 145})
	// Centered thumb-scoop notch
	scoopW := deckW * 0.14
	scoopH := deckH * 0.36
	fillRoundedRect(dst, p.cx-scoopW*0.5, deckY, scoopW, scoopH, scoopH*0.5, color.NRGBA{124, 129, 138, 220})

	strokeRoundedRect(dst, lidX-1.5, lidY-1.5, lidW+3, lidH+3, lidR+1.5, 1.2, color.NRGBA{255, 255, 255, 65})
}

func renderPad(dst *image.RGBA, p devicePlacement, wall image.Image, isDark bool) {
	bezel := math.Max(14, math.Min(p.screenW, p.screenH)*0.046)
	bodyW := p.screenW + bezel*2
	bodyH := p.screenH + bezel*2
	bodyX := p.cx - bodyW*0.5
	bodyY := p.cy - bodyH*0.5
	bodyR := math.Max(20, math.Min(bodyW, bodyH)*0.068)

	drawDeviceShadow(dst, bodyX, bodyY, bodyW, bodyH, bodyR, 0.95, isDark)

	// Side subtle hardware buttons (top-right volume rockers)
	fillRoundedRect(dst, bodyX+bodyW-1, bodyY+bodyH*0.18, 4, bodyH*0.09, 2, color.NRGBA{148, 153, 164, 255})
	fillRoundedRect(dst, bodyX+bodyW-1, bodyY+bodyH*0.30, 4, bodyH*0.09, 2, color.NRGBA{148, 153, 164, 255})

	// Space-gray anodized metallic chassis
	fillRoundedRectVGrad(dst, bodyX-3, bodyY-3, bodyW+6, bodyH+6, bodyR+3,
		color.NRGBA{198, 202, 210, 255}, color.NRGBA{112, 118, 128, 255})
	// Uniform slim jet-black glass bezel
	fillRoundedRectVGrad(dst, bodyX, bodyY, bodyW, bodyH, bodyR,
		color.NRGBA{16, 18, 22, 255}, color.NRGBA{10, 12, 16, 255})

	// Rounded display screen
	scrX := bodyX + bezel
	scrY := bodyY + bezel
	scrR := math.Max(10, bodyR-bezel*0.62)
	drawScreenWallpaper(dst, wall, scrX, scrY, p.screenW, p.screenH, scrR, isDark)

	// Subtle landscape front camera dot on top bezel
	fillCircle(dst, p.cx, bodyY+bezel*0.5, math.Max(2.5, bezel*0.16), color.NRGBA{46, 54, 68, 220})
	fillCircle(dst, p.cx-0.6, bodyY+bezel*0.5-0.6, math.Max(0.9, bezel*0.05), color.NRGBA{110, 140, 195, 160})

	// Crisp specular edge highlight
	strokeRoundedRect(dst, bodyX-2, bodyY-2, bodyW+4, bodyH+4, bodyR+2, 1.3, color.NRGBA{255, 255, 255, 78})
}

func renderPhone(dst *image.RGBA, p devicePlacement, wall image.Image, isDark bool) {
	bezel := math.Max(10, p.screenW*0.044)
	bodyW := p.screenW + bezel*2
	bodyH := p.screenH + bezel*2
	bodyX := p.cx - bodyW*0.5
	bodyY := p.cy - bodyH*0.5
	bodyR := math.Max(28, bodyW*0.155)

	drawDeviceShadow(dst, bodyX, bodyY, bodyW, bodyH, bodyR, 1.0, isDark)

	// Side titanium buttons (left volume + right power)
	fillRoundedRect(dst, bodyX-4.5, bodyY+bodyH*0.21, 4, bodyH*0.075, 2, color.NRGBA{142, 146, 156, 255})
	fillRoundedRect(dst, bodyX-4.5, bodyY+bodyH*0.31, 4, bodyH*0.075, 2, color.NRGBA{142, 146, 156, 255})
	fillRoundedRect(dst, bodyX+bodyW+0.5, bodyY+bodyH*0.26, 4, bodyH*0.11, 2, color.NRGBA{142, 146, 156, 255})

	// Brushed titanium outer frame
	fillRoundedRectVGrad(dst, bodyX-3.5, bodyY-3.5, bodyW+7, bodyH+7, bodyR+3,
		color.NRGBA{202, 204, 210, 255}, color.NRGBA{108, 112, 120, 255})
	// Black OLED glass bezel
	fillRoundedRectVGrad(dst, bodyX, bodyY, bodyW, bodyH, bodyR,
		color.NRGBA{14, 15, 19, 255}, color.NRGBA{9, 10, 14, 255})

	// Rounded OLED screen
	scrX := bodyX + bezel
	scrY := bodyY + bezel
	scrR := math.Max(18, bodyR-bezel*0.72)
	drawScreenWallpaper(dst, wall, scrX, scrY, p.screenW, p.screenH, scrR, isDark)

	// Dynamic Island pill
	diW := p.screenW * 0.30
	diH := math.Max(11, p.screenW*0.068)
	diY := scrY + p.screenW*0.042
	fillRoundedRect(dst, p.cx-diW*0.5, diY, diW, diH, diH*0.5, color.NRGBA{10, 11, 14, 255})
	fillCircle(dst, p.cx+diW*0.26, diY+diH*0.5, diH*0.24, color.NRGBA{32, 44, 68, 230})

	// Minimalist lock-screen time indicator (or frosted dock pill on secondary home screen)
	if !p.isHomeScreen {
		clockTopY := diY + diH + p.screenH*0.046
		clockH := math.Max(26, p.screenW*0.185)
		drawLockScreenClock(dst, p.cx, clockTopY, clockH)
	} else {
		// Subtle frosted home-screen dock pill
		dockW := p.screenW * 0.84
		dockH := math.Max(26, p.screenH*0.088)
		dockY := scrY + p.screenH - dockH - p.screenH*0.045
		fillRoundedRect(dst, p.cx-dockW*0.5, dockY, dockW, dockH, dockH*0.36, color.NRGBA{255, 255, 255, 58})
	}

	// Clean bottom home indicator capsule
	barW := p.screenW * 0.36
	barH := math.Max(3.2, p.screenW*0.015)
	fillRoundedRect(dst, p.cx-barW*0.5, scrY+p.screenH-barH*3.2, barW, barH, barH*0.5, color.NRGBA{255, 255, 255, 195})

	// Specular frame rim highlight
	strokeRoundedRect(dst, bodyX-2.5, bodyY-2.5, bodyW+5, bodyH+5, bodyR+2.5, 1.4, color.NRGBA{255, 255, 255, 86})
}

func renderWatch(dst *image.RGBA, p devicePlacement, wall image.Image, isDark bool) {
	bezel := math.Max(11, p.screenW*0.085)
	bodyW := p.screenW + bezel*2
	bodyH := p.screenH + bezel*2
	bodyX := p.cx - bodyW*0.5
	bodyY := p.cy - bodyH*0.5
	bodyR := math.Max(26, bodyW*0.24)

	strapW := bodyW * 0.58
	strapH := bodyH * 0.34
	strapR := strapW * 0.22
	topStrapY := bodyY - strapH + bodyR*0.42
	botStrapY := bodyY + bodyH - bodyR*0.42

	// Soft shadow for straps + watch case
	drawSoftShadow(dst, p.cx-strapW*0.5, topStrapY, strapW, bodyH+strapH*2-bodyR*0.84, strapR, 0, 14, 24, 0.22, isDark)
	drawDeviceShadow(dst, bodyX, bodyY, bodyW, bodyH, bodyR, 0.82, isDark)

	// Top & bottom matte fluorocarbon strap stubs
	strapTopC := color.NRGBA{68, 73, 84, 255}
	strapMidC := color.NRGBA{90, 96, 108, 255}
	strapBotC := color.NRGBA{56, 60, 70, 255}
	fillRoundedRectHGrad(dst, p.cx-strapW*0.5, topStrapY, strapW, strapH, strapR, strapTopC, strapMidC, strapBotC)
	fillRoundedRectHGrad(dst, p.cx-strapW*0.5, botStrapY, strapW, strapH, strapR, strapTopC, strapMidC, strapBotC)

	// Digital Crown + flush side button on right edge
	crownW := math.Max(9, bodyW*0.072)
	crownH := math.Max(22, bodyH*0.185)
	crownX := bodyX + bodyW + 1
	crownY := bodyY + bodyH*0.22
	fillRoundedRectVGrad(dst, crownX, crownY, crownW, crownH, crownW*0.42,
		color.NRGBA{214, 218, 226, 255}, color.NRGBA{124, 130, 142, 255})
	// Subtle ribbed crown grooves
	for g := 0.25; g <= 0.78; g += 0.24 {
		gy := crownY + crownH*g
		fillRoundedRect(dst, crownX+1, gy, crownW-2, 1.4, 0.7, color.NRGBA{72, 76, 86, 140})
	}
	// Side button below crown
	btnH := bodyH * 0.20
	fillRoundedRectVGrad(dst, bodyX+bodyW+0.5, bodyY+bodyH*0.52, crownW*0.55, btnH, 2.5,
		color.NRGBA{186, 190, 198, 255}, color.NRGBA{116, 122, 132, 255})

	// Brushed metallic titanium watch case
	fillRoundedRectVGrad(dst, bodyX-3.5, bodyY-3.5, bodyW+7, bodyH+7, bodyR+3,
		color.NRGBA{206, 210, 218, 255}, color.NRGBA{112, 117, 128, 255})
	// Curved glossy black glass housing
	fillRoundedRectVGrad(dst, bodyX, bodyY, bodyW, bodyH, bodyR,
		color.NRGBA{14, 15, 19, 255}, color.NRGBA{8, 9, 12, 255})

	// Rounded watch display screen
	scrX := bodyX + bezel
	scrY := bodyY + bezel
	scrR := math.Max(16, bodyR-bezel*0.65)
	drawScreenWallpaper(dst, wall, scrX, scrY, p.screenW, p.screenH, scrR, isDark)

	// Crisp titanium bezel specular rim
	strokeRoundedRect(dst, bodyX-2.5, bodyY-2.5, bodyW+5, bodyH+5, bodyR+2.5, 1.4, color.NRGBA{255, 255, 255, 88})
}

func mockupLayoutForAspect(aspect string) (canvasW, canvasH int, deskRatio float64, placements map[string]devicePlacement) {
	switch strings.TrimSpace(aspect) {
	case "3:4":
		return 1500, 2000, 0.80, map[string]devicePlacement{
			"pc":     {kind: "pc", cx: 750, cy: 465, screenW: 1120, screenH: 630, zOrder: 1},
			"laptop": {kind: "laptop", cx: 475, cy: 1180, screenW: 590, screenH: 384, zOrder: 2},
			"pad":    {kind: "pad", cx: 475, cy: 1685, screenW: 540, screenH: 405, zOrder: 3},
			"phone2": {kind: "phone2", cx: 455, cy: 1245, screenW: 280, screenH: 588, zOrder: 2, isHomeScreen: true},
			"phone":  {kind: "phone", cx: 1025, cy: 1475, screenW: 300, screenH: 630, zOrder: 4},
			"watch":  {kind: "watch", cx: 1308, cy: 1685, screenW: 152, screenH: 186, zOrder: 5},
		}
	case "16:9":
		return 2400, 1350, 0.77, map[string]devicePlacement{
			"pc":     {kind: "pc", cx: 1200, cy: 445, screenW: 1120, screenH: 630, zOrder: 1},
			"laptop": {kind: "laptop", cx: 560, cy: 895, screenW: 640, screenH: 416, zOrder: 2},
			"phone2": {kind: "phone2", cx: 610, cy: 925, screenW: 248, screenH: 520, zOrder: 2, isHomeScreen: true},
			"pad":    {kind: "pad", cx: 1275, cy: 995, screenW: 500, screenH: 375, zOrder: 3},
			"phone":  {kind: "phone", cx: 1790, cy: 945, screenW: 248, screenH: 520, zOrder: 4},
			"watch":  {kind: "watch", cx: 2040, cy: 1070, screenW: 142, screenH: 172, zOrder: 5},
		}
	default: // "4:3"
		return 2000, 1500, 0.78, map[string]devicePlacement{
			"pc":     {kind: "pc", cx: 1000, cy: 465, screenW: 1040, screenH: 585, zOrder: 1},
			"laptop": {kind: "laptop", cx: 465, cy: 945, screenW: 600, screenH: 390, zOrder: 2},
			"phone2": {kind: "phone2", cx: 440, cy: 980, screenW: 248, screenH: 520, zOrder: 2, isHomeScreen: true},
			"pad":    {kind: "pad", cx: 1100, cy: 1065, screenW: 480, screenH: 360, zOrder: 3},
			"phone":  {kind: "phone", cx: 1565, cy: 1015, screenW: 248, screenH: 520, zOrder: 4},
			"watch":  {kind: "watch", cx: 1810, cy: 1145, screenW: 136, screenH: 166, zOrder: 5},
		}
	}
}

// POST /api/wallpaper/mockup (#994)
// Deterministically composites up to 5 real generated wallpapers into a crisp,
// studio-grade multi-device showcase cover image with 0 AI cost.
func (s *Server) wallpaperMockup(w http.ResponseWriter, r *http.Request) (any, error) {
	var body wallpaperMockupReq
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	aspect := strings.TrimSpace(body.Aspect)
	switch aspect {
	case "", "4:3":
		aspect = "4:3"
	case "3:4", "16:9":
	default:
		return nil, bad("不支持的样机画幅比例：" + aspect)
	}

	backdrop := strings.ToLower(strings.TrimSpace(body.Backdrop))
	switch backdrop {
	case "", "auto":
		backdrop = "auto"
	case "light", "dark":
	default:
		return nil, bad("不支持的棚拍背景模式：" + backdrop)
	}

	// Resolve optional master/fallback wallpaper image first.
	masterRaw := strings.TrimSpace(body.MasterImagePath)
	if masterRaw == "" {
		masterRaw = strings.TrimSpace(body.FallbackPath)
	}
	var masterImg image.Image
	if masterRaw != "" {
		src, status, err := s.resolveWallpaperSource(r.Context(), masterRaw, "")
		if status == http.StatusForbidden {
			return nil, err
		}
		if err == nil && src != nil {
			if decoded, dErr := src.decodeImage(); dErr == nil {
				masterImg = decoded
			}
		}
	}

	type assignedSlot struct {
		placementKey string
		img          image.Image
		hasRealImage bool
	}

	assigned := make(map[string]*assignedSlot)
	var firstSample image.Image
	standardOrder := []string{"pc", "laptop", "pad", "phone", "watch"}

	for _, sl := range body.Slots {
		dev := normalizeWallpaperDevice(sl.Device)
		if dev == "" {
			dev = normalizeWallpaperDevice(sl.ID)
		}
		if dev == "" {
			continue
		}

		// Map duplicate phone (e.g. Blogger 5-piece: phone_lock + phone_home) to phone2 cleanly.
		pKey := dev
		if _, exists := assigned[pKey]; exists {
			if dev == "phone" && assigned["phone2"] == nil {
				pKey = "phone2"
			} else {
				// Pick first unused standard slot if duplicate device type was sent
				placed := false
				for _, cand := range standardOrder {
					if assigned[cand] == nil {
						pKey = cand
						placed = true
						break
					}
				}
				if !placed {
					continue
				}
			}
		}

		var slotImg image.Image
		if strings.TrimSpace(sl.ImagePath) != "" || strings.TrimSpace(sl.RemoteURL) != "" {
			src, status, err := s.resolveWallpaperSource(r.Context(), sl.ImagePath, sl.RemoteURL)
			if status == http.StatusForbidden {
				return nil, err
			}
			if err == nil && src != nil {
				if decoded, dErr := src.decodeImage(); dErr == nil {
					slotImg = decoded
				}
			}
		}

		if slotImg != nil {
			if firstSample == nil || pKey == "pc" {
				firstSample = slotImg
			}
			assigned[pKey] = &assignedSlot{
				placementKey: pKey,
				img:          slotImg,
				hasRealImage: true,
			}
		} else if masterImg != nil {
			assigned[pKey] = &assignedSlot{
				placementKey: pKey,
				img:          masterImg,
				hasRealImage: true,
			}
		} else {
			assigned[pKey] = &assignedSlot{
				placementKey: pKey,
				img:          nil,
				hasRealImage: false,
			}
		}
	}

	// If masterImagePath was provided, ensure a complete 5-device showcase by filling
	// any unmapped standard device slots from masterImg.
	if masterImg != nil {
		if firstSample == nil {
			firstSample = masterImg
		}
		for _, dev := range standardOrder {
			if assigned[dev] != nil {
				continue
			}
			if dev == "laptop" && assigned["phone2"] != nil {
				// Blogger 5-piece already occupies the left-mid slot with phone2
				continue
			}
			assigned[dev] = &assignedSlot{
				placementKey: dev,
				img:          masterImg,
				hasRealImage: true,
			}
		}
	}

	deviceCount := 0
	for _, a := range assigned {
		if a.hasRealImage {
			deviceCount++
		}
	}
	if deviceCount == 0 {
		return nil, bad("至少需要一张有效的本地壁纸图片才能合成多设备样机")
	}

	canvasW, canvasH, deskRatio, placements := mockupLayoutForAspect(aspect)
	canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))

	var pal studioPalette
	switch backdrop {
	case "light":
		pal = lightStudioPalette()
	case "dark":
		pal = darkStudioPalette()
	default:
		pal = computeAutoStudioPalette(firstSample)
	}
	renderStudioBackdrop(canvas, pal, deskRatio)

	// Draw in strict back-to-front z-order so overlapping foreground devices cast natural shadows.
	renderOrder := []string{"pc", "laptop", "phone2", "pad", "phone", "watch"}
	for _, key := range renderOrder {
		slot, ok := assigned[key]
		if !ok {
			continue
		}
		pl, ok := placements[key]
		if !ok {
			continue
		}
		switch pl.kind {
		case "pc":
			renderPCMonitor(canvas, pl, slot.img, pal.isDark)
		case "laptop":
			renderLaptop(canvas, pl, slot.img, pal.isDark)
		case "pad":
			renderPad(canvas, pl, slot.img, pal.isDark)
		case "phone", "phone2":
			renderPhone(canvas, pl, slot.img, pal.isDark)
		case "watch":
			renderWatch(canvas, pl, slot.img, pal.isDark)
		}
	}

	// Save result PNG under <WorksDir>/wallpapers/<sanitizedSuiteId>/
	suiteSeg := sanitizeWallpaperPathSeg(body.SuiteID, "default")
	outDir := filepath.Join(settings.Get().WorksDir, "wallpapers", suiteSeg)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建壁纸样机目录失败：%w", err)
	}
	aspectSlug := strings.ReplaceAll(aspect, ":", "x")
	fileName := fmt.Sprintf("mockup_%s_%s_%d.png", aspectSlug, backdrop, s.exportNow().UnixMilli())
	outPath := filepath.Join(outDir, fileName)

	var pngBuf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&pngBuf, canvas); err != nil {
		return nil, fmt.Errorf("编码多设备样机图失败：%w", err)
	}

	tmp, err := os.CreateTemp(outDir, ".wallpaper-mockup-*.png.tmp")
	if err != nil {
		return nil, fmt.Errorf("写入多设备样机图失败：%w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(pngBuf.Bytes()); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, fmt.Errorf("写入多设备样机图失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return nil, fmt.Errorf("保存多设备样机图失败：%w", err)
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		_ = os.Remove(outPath)
		if err2 := os.Rename(tmpName, outPath); err2 != nil {
			_ = os.Remove(tmpName)
			return nil, fmt.Errorf("保存多设备样机图失败：%w", err2)
		}
	}

	absOut, err := filepath.Abs(outPath)
	if err != nil {
		absOut = outPath
	}

	return map[string]any{
		"path":        absOut,
		"url":         "/files/local?p=" + url.QueryEscape(absOut),
		"width":       canvasW,
		"height":      canvasH,
		"deviceCount": deviceCount,
	}, nil
}

// ============================================================================
// Lossless Resolution Pack Exporter (POST /api/wallpaper/export)
// ============================================================================

type wallpaperExportPlanItem struct {
	isMockup    bool
	mockupName  string
	label       string
	source      *resolvedWallpaperSource
	exactResize bool
	targetW     int
	targetH     int
}

func encodeImagePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func deduplicateExportFileName(name string, used map[string]bool) string {
	lower := strings.ToLower(name)
	if !used[lower] {
		used[lower] = true
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 2; i < 10000; i++ {
		cand := fmt.Sprintf("%s_%d%s", stem, i, ext)
		if !used[strings.ToLower(cand)] {
			used[strings.ToLower(cand)] = true
			return cand
		}
	}
	return name
}

func writeBytesAtomic(dstPath string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".handraw-wp-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		_ = os.Remove(dstPath)
		if err2 := os.Rename(tmpName, dstPath); err2 != nil {
			_ = os.Remove(tmpName)
			return err2
		}
	}
	return nil
}

// POST /api/wallpaper/export (#994)
// Exports the wallpaper suite showcase mockup(s) and all device wallpapers via
// "zip", "pick_dir", or "downloads", streaming one image at a time to keep RAM
// usage bounded even on large 4K packs.
func (s *Server) wallpaperExport(w http.ResponseWriter, r *http.Request) (any, error) {
	var body wallpaperExportReq
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "zip"
	}
	switch mode {
	case "zip", "pick_dir", "downloads":
	default:
		return nil, bad("不支持的导出模式：" + mode)
	}

	hasMockupReq := body.IncludeMockup && (strings.TrimSpace(body.MockupPath) != "" || strings.TrimSpace(body.AIMockupPath) != "")
	if len(body.Items) == 0 && !hasMockupReq {
		return nil, bad("没有可导出的壁纸文件")
	}

	// Pass 1: lightweight path validation & source resolution (0 full-res pixel buffering).
	plan := make([]wallpaperExportPlanItem, 0, len(body.Items)+2)
	skipped := 0

	planMockup := func(rawPath, targetName string) error {
		if strings.TrimSpace(rawPath) == "" {
			return nil
		}
		src, status, err := s.resolveWallpaperSource(r.Context(), rawPath, "")
		if status == http.StatusForbidden {
			return err
		}
		if err != nil || src == nil {
			skipped++
			return nil
		}
		plan = append(plan, wallpaperExportPlanItem{
			isMockup:   true,
			mockupName: targetName,
			source:     src,
		})
		return nil
	}

	if body.IncludeMockup {
		if err := planMockup(body.MockupPath, "00_五件套多设备展示首图.png"); err != nil {
			return nil, err
		}
		if err := planMockup(body.AIMockupPath, "00_AI实景桌搭展示图.png"); err != nil {
			return nil, err
		}
	}

	plannedItems := 0
	for _, it := range body.Items {
		if plannedItems >= maxWallpaperExportSize {
			break
		}
		if strings.TrimSpace(it.ImagePath) == "" && strings.TrimSpace(it.RemoteURL) == "" {
			skipped++
			continue
		}
		src, status, err := s.resolveWallpaperSource(r.Context(), it.ImagePath, it.RemoteURL)
		if status == http.StatusForbidden {
			return nil, err
		}
		if err != nil || src == nil {
			skipped++
			continue
		}
		plannedItems++
		label := sanitizeWallpaperFileStem(it.Label, sanitizeWallpaperFileStem(it.ID, fmt.Sprintf("壁纸_%02d", plannedItems)))
		tw, th := 0, 0
		exact := body.ExactResize && it.TargetWidth > 0 && it.TargetHeight > 0
		if exact {
			tw, th = clampWallpaperExportDims(it.TargetWidth, it.TargetHeight)
		}
		plan = append(plan, wallpaperExportPlanItem{
			label:       label,
			source:      src,
			exactResize: exact,
			targetW:     tw,
			targetH:     th,
		})
	}

	if len(plan) == 0 {
		return nil, bad("没有找到可导出的壁纸文件")
	}

	// Render one entry at a time so only a single decoded/encoded image resides in RAM.
	usedNames := make(map[string]bool, len(plan))
	itemSeq := 0
	materializeOne := func(p wallpaperExportPlanItem) (fileName string, data []byte, ok bool, err error) {
		raw, rErr := p.source.readBytes()
		if rErr != nil || len(raw) == 0 {
			skipped++
			return "", nil, false, nil
		}
		if p.isMockup {
			outBytes := raw
			if sniffImageExt(raw) != ".png" {
				if img, _, dErr := image.Decode(bytes.NewReader(raw)); dErr == nil {
					if encoded, eErr := encodeImagePNG(img); eErr == nil {
						outBytes = encoded
					}
				}
			}
			return deduplicateExportFileName(p.mockupName, usedNames), outBytes, true, nil
		}

		itemSeq++
		if p.exactResize && p.targetW > 0 && p.targetH > 0 {
			img, _, dErr := image.Decode(bytes.NewReader(raw))
			if dErr != nil {
				skipped++
				itemSeq--
				return "", nil, false, nil
			}
			resized := centerCropAndScale(img, p.targetW, p.targetH)
			outBytes, eErr := encodeImagePNG(resized)
			if eErr != nil {
				return "", nil, false, fmt.Errorf("导出壁纸编码失败：%w", eErr)
			}
			name := fmt.Sprintf("%02d_%s_%dx%d.png", itemSeq, p.label, p.targetW, p.targetH)
			return deduplicateExportFileName(name, usedNames), outBytes, true, nil
		}

		ext := p.source.ext
		if ext == "" {
			ext = sniffImageExt(raw)
		}
		if ext == "" {
			ext = ".png"
		}
		name := fmt.Sprintf("%02d_%s%s", itemSeq, p.label, ext)
		return deduplicateExportFileName(name, usedNames), raw, true, nil
	}

	suiteStem := sanitizeWallpaperFileStem(body.SuiteName, "壁纸五件套")

	if mode == "zip" {
		exportDir := filepath.Join(settings.Get().WorksDir, "exports")
		if err := os.MkdirAll(exportDir, 0o755); err != nil {
			return nil, fmt.Errorf("创建导出目录失败：%w", err)
		}
		rawName := fmt.Sprintf("%s_%s.zip", suiteStem, s.exportNow().Format("20060102_150405"))
		outPath := uniqueDestPath(exportDir, rawName)
		fileName := filepath.Base(outPath)

		tmpFile, err := os.CreateTemp(exportDir, ".handraw-wp-export-*.zip.tmp")
		if err != nil {
			return nil, fmt.Errorf("创建壁纸压缩包失败：%w", err)
		}
		tmpPath := tmpFile.Name()
		cleanupTmp := func() {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}

		zw := zip.NewWriter(tmpFile)
		written := 0
		for _, p := range plan {
			entryName, data, ok, mErr := materializeOne(p)
			if mErr != nil {
				_ = zw.Close()
				cleanupTmp()
				return nil, mErr
			}
			if !ok {
				continue
			}
			fw, err := zw.Create(entryName)
			if err != nil {
				_ = zw.Close()
				cleanupTmp()
				return nil, fmt.Errorf("写入压缩包条目失败：%w", err)
			}
			if _, err := fw.Write(data); err != nil {
				_ = zw.Close()
				cleanupTmp()
				return nil, fmt.Errorf("写入压缩包失败：%w", err)
			}
			written++
		}
		if err := zw.Close(); err != nil {
			cleanupTmp()
			return nil, fmt.Errorf("完成压缩包写入失败：%w", err)
		}
		if err := tmpFile.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return nil, fmt.Errorf("关闭压缩包文件失败：%w", err)
		}
		if written == 0 {
			_ = os.Remove(tmpPath)
			return nil, bad("没有找到可导出的壁纸文件")
		}
		if err := os.Rename(tmpPath, outPath); err != nil {
			_ = os.Remove(outPath)
			if err2 := os.Rename(tmpPath, outPath); err2 != nil {
				_ = os.Remove(tmpPath)
				return nil, fmt.Errorf("保存压缩包失败：%w", err2)
			}
		}

		tok := s.registerExportDownload(outPath, fileName)
		revealed := false
		if body.Reveal && s.Host != nil {
			revealed = s.Host.OpenPath(outPath) == nil
		}
		return map[string]any{
			"ok":          true,
			"mode":        "zip",
			"count":       written,
			"skipped":     skipped,
			"path":        outPath,
			"fileName":    fileName,
			"downloadUrl": "/api/images/export-download?token=" + tok,
			"revealed":    revealed,
		}, nil
	}

	var dstDir string
	if mode == "downloads" {
		dlDir := resolveUserDownloadsDir()
		if dlDir == "" {
			return nil, bad("无法定位系统「下载」文件夹")
		}
		folderName := fmt.Sprintf("%s_%s", suiteStem, s.exportNow().Format("20060102_150405"))
		dstDir = uniqueDestDir(dlDir, folderName)
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return nil, fmt.Errorf("创建导出目录失败：%w", err)
		}
	} else {
		picker, ok := s.Host.(interface{ PickDirectory() (string, error) })
		if !ok || picker == nil {
			return nil, &apiError{
				Status: http.StatusBadRequest,
				Code:   "pick_dir_unsupported",
				Msg:    "当前浏览器模式不支持选择本地目录，请使用打包 ZIP 下载",
			}
		}
		picked, err := picker.PickDirectory()
		if err != nil {
			return nil, err
		}
		dstDir = strings.TrimSpace(picked)
		if dstDir == "" {
			return map[string]any{"ok": false, "canceled": true}, nil
		}
	}

	savedPaths := make([]string, 0, len(plan))
	for _, p := range plan {
		entryName, data, ok, mErr := materializeOne(p)
		if mErr != nil {
			return nil, mErr
		}
		if !ok {
			continue
		}
		dst := uniqueDestPath(dstDir, entryName)
		if err := writeBytesAtomic(dst, data); err != nil {
			return nil, fmt.Errorf("导出壁纸 %s 失败：%w", entryName, err)
		}
		savedPaths = append(savedPaths, dst)
	}
	if len(savedPaths) == 0 {
		return nil, bad("没有找到可导出的壁纸文件")
	}
	setLastSavedImageDir(dstDir)
	revealed := false
	if body.Reveal && s.Host != nil {
		revealed = s.Host.OpenPath(dstDir) == nil
	}

	return map[string]any{
		"ok":       true,
		"mode":     mode,
		"count":    len(savedPaths),
		"skipped":  skipped,
		"path":     dstDir,
		"dir":      dstDir,
		"fileName": filepath.Base(dstDir),
		"paths":    savedPaths,
		"revealed": revealed,
	}, nil
}
