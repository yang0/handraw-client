package server

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	_ "golang.org/x/image/webp"
)

func loadSlideRGBA(imgPath string) (*image.RGBA, error) {
	f, err := os.Open(imgPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	return rgba, nil
}

// detectHorizontalReadingBands inspects a comic slide for clean full-width horizontal gutters
// (paper white or solid ink divider lines) so the reading spotlight can progressively illuminate
// panel tiers top-to-bottom WITHOUT ever cropping or vertically slicing irregular speech bubbles (#342).
func detectHorizontalReadingBands(img *image.RGBA, layoutCode, role string) []NovelReadingBand {
	code := strings.ToUpper(strings.TrimSpace(layoutCode))
	isSB := strings.HasPrefix(code, "SB-")

	if img != nil {
		w := img.Bounds().Dx()
		h := img.Bounds().Dy()
		if w >= 200 && h >= 200 {
			splits := detectHorizontalGutterSplits(img)
			if len(splits) >= 1 && len(splits) <= 4 {
				edges := make([]float64, 0, len(splits)+2)
				edges = append(edges, 0.0)
				edges = append(edges, splits...)
				edges = append(edges, 1.0)
				var bands []NovelReadingBand
				for i := 0; i < len(edges)-1; i++ {
					if edges[i+1]-edges[i] >= 0.15 {
						bands = append(bands, NovelReadingBand{
							Y0: math.Round(edges[i]*1000) / 1000,
							Y1: math.Round(edges[i+1]*1000) / 1000,
						})
					}
				}
				if len(bands) >= 2 {
					return bands
				}
			}
		}
	}

	if isSB {
		switch code {
		case "SB-001", "SB-002":
			return []NovelReadingBand{
				{Y0: 0.0, Y1: 0.50},
				{Y0: 0.50, Y1: 1.0},
			}
		default: // SB-003, SB-004 and multi-tier storyboards
			return []NovelReadingBand{
				{Y0: 0.0, Y1: 0.34},
				{Y0: 0.34, Y1: 0.67},
				{Y0: 0.67, Y1: 1.0},
			}
		}
	}

	if strings.EqualFold(strings.TrimSpace(role), "cover") {
		return []NovelReadingBand{{Y0: 0.0, Y1: 1.0}}
	}
	// Story cards (SC-*): gentle upper-hook -> lower-scene 2-zone sweep
	return []NovelReadingBand{
		{Y0: 0.0, Y1: 0.46},
		{Y0: 0.46, Y1: 1.0},
	}
}

func detectHorizontalGutterSplits(img *image.RGBA) []float64 {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	startY := int(float64(h) * 0.18)
	endY := int(float64(h) * 0.82)
	marginX := int(float64(w) * 0.08)
	stepX := maxInt(2, w/72)

	var candidates []int
	for y := startY; y < endY; y++ {
		var sum, sumSq float64
		cnt := 0
		for x := marginX; x < w-marginX; x += stepX {
			off := img.PixOffset(x, y)
			lum := 0.299*float64(img.Pix[off]) + 0.587*float64(img.Pix[off+1]) + 0.114*float64(img.Pix[off+2])
			sum += lum
			sumSq += lum * lum
			cnt++
		}
		if cnt < 6 {
			continue
		}
		mean := sum / float64(cnt)
		variance := sumSq/float64(cnt) - mean*mean
		if variance < 36 && (mean >= 232 || mean <= 28) {
			candidates = append(candidates, y)
		}
	}

	var splits []float64
	i := 0
	for i < len(candidates) {
		j := i
		for j+1 < len(candidates) && candidates[j+1]-candidates[j] <= 10 {
			j++
		}
		mid := float64(candidates[i]+candidates[j]) * 0.5 / float64(h)
		if len(splits) == 0 || mid-splits[len(splits)-1] >= 0.20 {
			splits = append(splits, mid)
		}
		i = j + 1
	}
	return splits
}

// inferShotAtmosphere picks a subtle hand-drawn living particle atmosphere from scene/theme text.
func inferShotAtmosphere(mode, text string, shotIdx int) string {
	if mode != "" && mode != "auto" {
		return mode
	}
	s := strings.ToLower(text)
	switch {
	case strings.Contains(s, "雪") || strings.Contains(s, "冰") || strings.Contains(s, "寒冬") || strings.Contains(s, "冷宫"):
		return "snow"
	case strings.Contains(s, "雨") || strings.Contains(s, "雷") || strings.Contains(s, "湿"):
		return "rain"
	case strings.Contains(s, "火") || strings.Contains(s, "炭") || strings.Contains(s, "烬") || strings.Contains(s, "战") || strings.Contains(s, "杀") || strings.Contains(s, "血"):
		return "embers"
	case strings.Contains(s, "烛") || strings.Contains(s, "灯") || strings.Contains(s, "夜") || strings.Contains(s, "殿") || strings.Contains(s, "室内"):
		return "candle"
	default:
		if shotIdx%2 == 0 {
			return "dust"
		}
		return "candle"
	}
}

func canonicalizeShotTransition(preset, presentationMode string, shotIdx int) string {
	p := strings.ToLower(strings.TrimSpace(preset))
	switch p {
	case "scroll_glide", "page_curl", "comic_slash", "ink_dissolve", "flash_cut":
		if presentationMode == "page_spotlight" && p == "scroll_glide" {
			if shotIdx%2 == 1 {
				return "page_curl"
			}
			return "ink_dissolve"
		}
		return p
	case "impact_hit", "crash_push":
		if shotIdx == 0 {
			return "ink_dissolve"
		}
		return "comic_slash"
	case "cliffhanger_pull":
		return "ink_dissolve"
	default:
		if shotIdx == 0 {
			return "ink_dissolve"
		}
		if presentationMode == "page_spotlight" {
			if shotIdx%2 == 1 {
				return "page_curl"
			}
			return "ink_dissolve"
		}
		return "scroll_glide"
	}
}

// buildShotCameraChoreography plans non-cropping 60fps Audio-Webtoon transition grammar
// and horizontal reading bands for spotlight illumination (#342).
func buildShotCameraChoreography(
	img *image.RGBA,
	layoutCode, role, visualKind, themeText, presentationMode string,
	shotIdx, totalShots int,
	prevPreset string,
) (preset string, panelCount int, impactFlash bool, bands []NovelReadingBand) {
	bands = detectHorizontalReadingBands(img, layoutCode, role)
	panelCount = maxInt(1, len(bands))

	hasClimaxKw := strings.Contains(themeText, "骤缩") || strings.Contains(themeText, "破门") ||
		strings.Contains(themeText, "滴血") || strings.Contains(themeText, "反转") ||
		strings.Contains(themeText, "惊变") || strings.Contains(themeText, "斩") ||
		strings.Contains(themeText, "咚") || strings.Contains(themeText, "轰")

	switch {
	case shotIdx == 0:
		preset = "ink_dissolve"
	case shotIdx == 1 && prevPreset == "ink_dissolve":
		// Opening cover -> first story page: turn the comic book page!
		preset = "page_curl"
	case hasClimaxKw && prevPreset != "comic_slash" && prevPreset != "flash_cut":
		preset = "comic_slash"
		impactFlash = true
	case presentationMode == "page_spotlight":
		if prevPreset == "page_curl" {
			preset = "ink_dissolve"
		} else {
			preset = "page_curl"
		}
	default:
		preset = "scroll_glide"
	}
	return preset, panelCount, impactFlash, bands
}

func easeInOutCubic(u float64) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	if u < 0.5 {
		return 4 * u * u * u
	}
	p := -2*u + 2
	return 1.0 - (p*p*p)*0.5
}

func easeInOutQuint(u float64) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	return u * u * u * (u*(u*6.0-15.0) + 10.0)
}

func smoothCosineStep(edge0, edge1, x float64) float64 {
	if edge1 <= edge0 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := (x - edge0) / (edge1 - edge0)
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return 0.5 - 0.5*math.Cos(t*math.Pi)
}

// buildMoodBackdropRGB pre-computes a blurred, darkened atmospheric stage derived from
// the slide artwork's own palette so full-width comic cards sit over rich matched tones.
func buildMoodBackdropRGB(src *image.RGBA, outW, outH int) []byte {
	gw, gh := 36, 64
	grid := make([][3]float64, gw*gh)
	sw := src.Bounds().Dx()
	sh := src.Bounds().Dy()

	for gy := 0; gy < gh; gy++ {
		sy := minInt(sh-1, (gy*sh)/gh)
		for gx := 0; gx < gw; gx++ {
			sx := minInt(sw-1, (gx*sw)/gw)
			off := src.PixOffset(sx, sy)
			r := float64(src.Pix[off])*0.26 + 18
			g := float64(src.Pix[off+1])*0.23 + 15
			b := float64(src.Pix[off+2])*0.20 + 13
			grid[gy*gw+gx] = [3]float64{r, g, b}
		}
	}

	tmp := make([][3]float64, gw*gh)
	for pass := 0; pass < 3; pass++ {
		for y := 0; y < gh; y++ {
			for x := 0; x < gw; x++ {
				var sr, sg, sb, cnt float64
				for dy := -2; dy <= 2; dy++ {
					ny := minInt(gh-1, maxInt(0, y+dy))
					for dx := -2; dx <= 2; dx++ {
						nx := minInt(gw-1, maxInt(0, x+dx))
						c := grid[ny*gw+nx]
						sr += c[0]
						sg += c[1]
						sb += c[2]
						cnt++
					}
				}
				tmp[y*gw+x] = [3]float64{sr / cnt, sg / cnt, sb / cnt}
			}
		}
		copy(grid, tmp)
	}

	rgb := make([]byte, outW*outH*3)
	for y := 0; y < outH; y++ {
		fy := (float64(y) / float64(maxInt(1, outH-1))) * float64(gh-1)
		y0 := int(fy)
		y1 := minInt(gh-1, y0+1)
		wy := fy - float64(y0)
		nyNorm := (float64(y)/float64(outH) - 0.5) * 2.0

		for x := 0; x < outW; x++ {
			fx := (float64(x) / float64(maxInt(1, outW-1))) * float64(gw-1)
			x0 := int(fx)
			x1 := minInt(gw-1, x0+1)
			wx := fx - float64(x0)

			c00 := grid[y0*gw+x0]
			c10 := grid[y0*gw+x1]
			c01 := grid[y1*gw+x0]
			c11 := grid[y1*gw+x1]

			nxNorm := (float64(x)/float64(outW) - 0.5) * 2.0
			vig := math.Max(0.45, 1.0-0.22*(nxNorm*nxNorm+nyNorm*nyNorm))

			idx := (y*outW + x) * 3
			for ch := 0; ch < 3; ch++ {
				top := c00[ch]*(1-wx) + c10[ch]*wx
				bot := c01[ch]*(1-wx) + c11[ch]*wx
				val := (top*(1-wy) + bot*wy) * vig
				rgb[idx+ch] = uint8(math.Max(0, math.Min(255, val)))
			}
		}
	}
	return rgb
}

func catmullRomWeight(x float64) float64 {
	ax := math.Abs(x)
	if ax <= 1.0 {
		return 1.5*ax*ax*ax - 2.5*ax*ax + 1.0
	}
	if ax < 2.0 {
		return -0.5*ax*ax*ax + 2.5*ax*ax - 4.0*ax + 2.0
	}
	return 0
}

// mitchellNetravaliWeight evaluates the Mitchell-Netravali cubic kernel (B=1/3, C=1/3),
// which maintains near-flat frequency response across all fractional sub-pixel phases [0..1)
// so slow 60fps vertical comic glides never pulse between sharp and blurry (#359).
func mitchellNetravaliWeight(x float64) float64 {
	ax := math.Abs(x)
	if ax < 1.0 {
		return (7.0/6.0)*ax*ax*ax - 2.0*ax*ax + 8.0/9.0
	}
	if ax < 2.0 {
		return (-7.0/18.0)*ax*ax*ax + 2.0*ax*ax - (10.0/3.0)*ax + 16.0/9.0
	}
	return 0
}

// resampleCardRGB24 resamples src once into a razor-sharp RGB24 buffer of exact dimensions
// cardW x cardH using separable Catmull-Rom / area-aware filtering so speech bubbles and
// hand-drawn ink lines never shimmer during 60fps sub-pixel vertical scrolling.
func resampleCardRGB24(src *image.RGBA, cardW, cardH int) []byte {
	sw := src.Bounds().Dx()
	sh := src.Bounds().Dy()
	if cardW <= 0 || cardH <= 0 || sw <= 0 || sh <= 0 {
		return nil
	}
	scaleX := float64(sw) / float64(cardW)
	scaleY := float64(sh) / float64(cardH)
	supportX := math.Max(1.0, scaleX)
	supportY := math.Max(1.0, scaleY)

	// Pass 1: horizontal resample (sw -> cardW) for all sh rows
	horiz := make([]float32, sh*cardW*3)
	type tap struct {
		idx int
		w   float32
	}
	xTaps := make([][]tap, cardW)
	for dx := 0; dx < cardW; dx++ {
		center := (float64(dx)+0.5)*scaleX - 0.5
		rad := 2.0 * supportX
		left := int(math.Floor(center - rad))
		right := int(math.Ceil(center + rad))
		var taps []tap
		var wSum float64
		for sx := left; sx <= right; sx++ {
			clamped := minInt(sw-1, maxInt(0, sx))
			w := catmullRomWeight((float64(sx) - center) / supportX)
			if math.Abs(w) < 1e-5 {
				continue
			}
			taps = append(taps, tap{idx: clamped * 4, w: float32(w)})
			wSum += w
		}
		if wSum == 0 {
			c := minInt(sw-1, maxInt(0, int(math.Round(center))))
			taps = []tap{{idx: c * 4, w: 1}}
			wSum = 1
		}
		inv := float32(1.0 / wSum)
		for i := range taps {
			taps[i].w *= inv
		}
		xTaps[dx] = taps
	}

	pix := src.Pix
	stride := src.Stride
	for sy := 0; sy < sh; sy++ {
		srcRow := pix[sy*stride:]
		dstRow := horiz[sy*cardW*3:]
		for dx, taps := range xTaps {
			var r, g, b float32
			for _, tp := range taps {
				r += float32(srcRow[tp.idx]) * tp.w
				g += float32(srcRow[tp.idx+1]) * tp.w
				b += float32(srcRow[tp.idx+2]) * tp.w
			}
			di := dx * 3
			dstRow[di] = r
			dstRow[di+1] = g
			dstRow[di+2] = b
		}
	}

	// Pass 2: vertical resample (sh -> cardH)
	out := make([]byte, cardW*cardH*3)
	for dy := 0; dy < cardH; dy++ {
		center := (float64(dy)+0.5)*scaleY - 0.5
		rad := 2.0 * supportY
		top := int(math.Floor(center - rad))
		bot := int(math.Ceil(center + rad))
		var taps []tap
		var wSum float64
		for sy := top; sy <= bot; sy++ {
			clamped := minInt(sh-1, maxInt(0, sy))
			w := catmullRomWeight((float64(sy) - center) / supportY)
			if math.Abs(w) < 1e-5 {
				continue
			}
			taps = append(taps, tap{idx: clamped * cardW * 3, w: float32(w)})
			wSum += w
		}
		if wSum == 0 {
			c := minInt(sh-1, maxInt(0, int(math.Round(center))))
			taps = []tap{{idx: c * cardW * 3, w: 1}}
			wSum = 1
		}
		inv := float32(1.0 / wSum)
		for i := range taps {
			taps[i].w *= inv
		}

		dstRow := out[dy*cardW*3:]
		rowBytes := cardW * 3
		for x3 := 0; x3 < rowBytes; x3++ {
			var v float32
			for _, tp := range taps {
				v += horiz[tp.idx+x3] * tp.w
			}
			if v <= 0 {
				dstRow[x3] = 0
			} else if v >= 255 {
				dstRow[x3] = 255
			} else {
				dstRow[x3] = uint8(v + 0.5)
			}
		}
	}
	return out
}

type preparedVideoShot struct {
	shot          NovelVideoShot
	transition    string // scroll_glide | page_curl | ink_dissolve | flash_cut
	spotlightMode string // auto | soft_sweep | off
	bands         []NovelReadingBand
	cardW         int
	cardH         int
	cardX0        int
	cardRGB       []byte // pre-resampled razor-sharp cardW * cardH * 3
	backdrop      []byte // outW * outH * 3
	ribbonTopY    float64
	ribbonBotY    float64
}

type cardRowLight struct {
	r uint32
	g uint32
	b uint32
}

func computeCardDimensions(srcW, srcH, outW, outH int, presentationMode string, hasSubtitles bool) (cardW, cardH, cardX0 int) {
	aspect := float64(srcW) / math.Max(1.0, float64(srcH))
	if aspect <= 0.61 && !hasSubtitles {
		cardW = outW
		cardH = maxInt(1, int(math.Round(float64(outW)/aspect)))
		return cardW, cardH, 0
	}
	// Pre-resample master card at ~95.6% of viewport width (exact integer pixel lock) so
	// horizontal manga strokes & speech bubble text stay 1:1 pixel-sharp with zero shimmer (#359).
	padX := maxInt(10, int(math.Round(float64(outW)*0.022)))
	cardW = outW - 2*padX
	cardH = maxInt(1, int(math.Round(float64(cardW)/aspect)))

	if presentationMode == "page_spotlight" || hasSubtitles {
		maxH := outH - 2*padX
		if hasSubtitles {
			maxH = int(float64(outH) * 0.75)
		}
		if cardH > maxH {
			cardH = maxH
			cardW = maxInt(1, int(math.Round(float64(cardH)*aspect)))
		}
	}
	cardX0 = (outW - cardW) / 2
	return cardW, cardH, cardX0
}

func shotTransitionDurMs(durMs int) float64 {
	d := float64(maxInt(600, durMs))
	return math.Min(580.0, math.Max(360.0, d*0.18))
}

// computeShotStagePose computes continuous floating-point (drawX0, drawTopY, drawW, drawH)
// for a comic page at reading progress readU in [0..1]:
// - 100% of horizontal width stays inside [0..outW] (zero bubble cropping!)
// - Smooth 2.5D forward breath (0.946 -> 0.992 of pre-filtered cardW)
// - Guided top-to-bottom vertical reading glide (~138px on 1920p) synchronized with narration
func computeShotStagePose(
	ps preparedVideoShot,
	outW, outH int,
	presentationMode string,
	hasSubtitles bool,
	readU float64,
	impactShiftY float64,
) (drawX0, drawTopY, drawW, drawH float64) {
	u := math.Max(0.0, math.Min(1.0, readU))
	smoothU := 0.30*u + 0.70*easeInOutCubic(u)

	baseW := float64(ps.cardW)
	baseH := float64(ps.cardH)
	vh := float64(outH)

	isCover := strings.EqualFold(ps.shot.Role, "cover") || ps.shot.Index == 0

	// 1. Pixel-locked 1:1 horizontal framing (zero 2D micro-zoom shimmer on manga ink & dialogue text! #359)
	drawW = baseW
	drawH = baseH
	drawX0 = float64((outW - ps.cardW) / 2)

	// 2. Vertical stage trajectory
	stageH := vh
	stageTop := 0.0
	if hasSubtitles {
		stageH = vh * 0.78
		stageTop = 16.0
	}

	if drawH > stageH*0.88 {
		// Tall vertical comic strip: scroll cleanly from top aligned to bottom aligned
		topStart := stageTop + math.Min(48.0, stageH*0.03)
		topEnd := stageTop + stageH - drawH - math.Min(48.0, stageH*0.03)
		if topEnd < topStart {
			drawTopY = topStart + (topEnd-topStart)*smoothU + impactShiftY
		} else {
			drawTopY = stageTop + (stageH-drawH)*0.5 + impactShiftY
		}
		return drawX0, drawTopY, drawW, drawH
	}

	centerTop := stageTop + (stageH-drawH)*0.5
	var glideAmp float64
	switch {
	case presentationMode == "page_spotlight":
		glideAmp = math.Min(vh*0.012, (stageH-drawH)*0.12)
	case isCover:
		glideAmp = math.Min(vh*0.014, (stageH-drawH)*0.14)
	default:
		// Story pages: start slightly lower (+3.7% vh = +71px) so top panels sit at natural eye-level,
		// and glide smoothly upward (-3.7% vh = -71px, 142px total travel) as lower climax panels speak!
		glideAmp = math.Min(vh*0.037, (stageH-drawH)*0.30)
	}
	offsetY := glideAmp * (1.0 - 2.0*smoothU)
	drawTopY = centerTop + offsetY + impactShiftY
	return drawX0, drawTopY, drawW, drawH
}

// computeReadingFocusRange maps exact timestamp tMsFloat inside shot ps to a smooth horizontal
// reading band [focusY0, focusY1] in [0..1] synchronized with spoken voiceover beats.
func computeReadingFocusRange(ps preparedVideoShot, tMsFloat float64) (focusY0, focusY1, settleAll float64) {
	bands := ps.bands
	if len(bands) <= 1 || ps.spotlightMode == "off" {
		return 0.0, 1.0, 1.0
	}
	startMs := float64(ps.shot.StartMs)
	durMs := math.Max(1.0, float64(ps.shot.DurationMs))
	localMs := math.Max(0, math.Min(durMs, tMsFloat-startMs))
	tNorm := localMs / durMs

	nB := len(bands)
	var bandPos float64
	if len(ps.shot.Beats) <= 1 {
		readSpan := math.Max(0.25, 1.0-shotTransitionDurMs(ps.shot.DurationMs)/durMs)
		u := math.Min(1.0, tNorm/readSpan)
		bandPos = u * float64(nB-1)
	} else {
		beats := ps.shot.Beats
		nb := len(beats)
		beatFloat := 0.0
		for bi, bt := range beats {
			bStart := float64(bt.StartMs)
			bEnd := float64(bt.EndMs)
			if bi+1 < nb {
				bEnd = float64(beats[bi+1].StartMs)
			} else {
				bEnd = float64(ps.shot.EndMs)
			}
			if tMsFloat >= bStart && (tMsFloat <= bEnd || bi == nb-1) {
				sub := 0.0
				if bEnd > bStart {
					sub = (tMsFloat - bStart) / (bEnd - bStart)
				}
				glide := 0.0
				if sub > 0.68 {
					glide = easeInOutCubic((sub - 0.68) / 0.32)
				}
				beatFloat = float64(bi) + glide
				break
			}
		}
		if nb > 1 {
			bandPos = math.Min(float64(nB-1), (beatFloat/float64(nb-1))*float64(nB-1))
		}
	}

	idx0 := minInt(nB-1, maxInt(0, int(math.Floor(bandPos))))
	idx1 := minInt(nB-1, idx0+1)
	frac := easeInOutCubic(bandPos - float64(idx0))

	focusY0 = bands[idx0].Y0 + (bands[idx1].Y0-bands[idx0].Y0)*frac
	focusY1 = bands[idx0].Y1 + (bands[idx1].Y1-bands[idx0].Y1)*frac

	if tNorm > 0.86 {
		settleAll = smoothCosineStep(0.86, 1.0, tNorm) * 0.88
	}
	return focusY0, focusY1, settleAll
}

// buildCardRowLight computes per-source-row warm theatrical reading light (RGB fixed-point 256 = 1.0x):
// active panel band glows with crisp warm sunlight (~102%), while unread lower panels rest in
// warm amber lamplight (~79% R, ~76% G, ~73% B) so eyes follow the narration naturally without gray stains!
func buildCardRowLight(ps preparedVideoShot, tMsFloat float64) []cardRowLight {
	lights := make([]cardRowLight, ps.cardH)
	isCover := strings.EqualFold(ps.shot.Role, "cover") || ps.shot.Index == 0
	if ps.spotlightMode == "off" || len(ps.bands) <= 1 || isCover {
		for y := range lights {
			lights[y] = cardRowLight{r: 256, g: 256, b: 256}
		}
		return lights
	}

	focusY0, focusY1, settleAll := computeReadingFocusRange(ps, tMsFloat)
	feather := 0.19 // wide cosine feather so diagonal borders & speech bubbles are never hard-sliced!
	invH := 1.0 / math.Max(1.0, float64(ps.cardH-1))

	readBase := [3]float64{0.87, 0.85, 0.82}
	unreadBase := [3]float64{0.80, 0.77, 0.73}
	activePeak := [3]float64{1.022, 1.012, 1.00}
	if ps.spotlightMode == "soft_sweep" {
		readBase = [3]float64{0.82, 0.79, 0.75}
		unreadBase = [3]float64{0.73, 0.70, 0.66}
	}

	for dy := 0; dy < ps.cardH; dy++ {
		yn := float64(dy) * invH
		var cr, cg, cb float64
		if yn >= focusY0 && yn <= focusY1 {
			cr, cg, cb = activePeak[0], activePeak[1], activePeak[2]
		} else if yn < focusY0 {
			u := smoothCosineStep(focusY0-feather, focusY0, yn)
			cr = readBase[0] + (activePeak[0]-readBase[0])*u
			cg = readBase[1] + (activePeak[1]-readBase[1])*u
			cb = readBase[2] + (activePeak[2]-readBase[2])*u
		} else {
			u := 1.0 - smoothCosineStep(focusY1, focusY1+feather, yn)
			cr = unreadBase[0] + (activePeak[0]-unreadBase[0])*u
			cg = unreadBase[1] + (activePeak[1]-unreadBase[1])*u
			cb = unreadBase[2] + (activePeak[2]-unreadBase[2])*u
		}
		if settleAll > 0 {
			cr = cr*(1.0-settleAll) + 0.99*settleAll
			cg = cg*(1.0-settleAll) + 0.99*settleAll
			cb = cb*(1.0-settleAll) + 0.99*settleAll
		}
		lights[dy] = cardRowLight{
			r: uint32(math.Round(math.Max(64, math.Min(266, cr*256.0)))),
			g: uint32(math.Round(math.Max(64, math.Min(266, cg*256.0)))),
			b: uint32(math.Round(math.Max(64, math.Min(266, cb*256.0)))),
		}
	}
	return lights
}

func blendBackdrops(dst, bgA, bgB []byte, weightB float64) {
	if weightB <= 0.002 || len(bgB) != len(dst) {
		copy(dst, bgA)
		return
	}
	if weightB >= 0.998 {
		copy(dst, bgB)
		return
	}
	wb := uint32(math.Round(weightB * 256.0))
	wa := 256 - wb
	for i := 0; i < len(dst); i++ {
		dst[i] = uint8((uint32(bgA[i])*wa + uint32(bgB[i])*wb) >> 8)
	}
}

// drawCardDropShadow renders a soft sub-pixel continuous floating gallery shadow behind the comic card
// onto the atmospheric backdrop with zero integer snapping during vertical glide (#359).
func drawCardDropShadow(dst []byte, outW, outH int, leftX, topY, drawW, drawH float64) {
	spread := maxInt(10, int(math.Round(float64(outW)*0.018)))
	spreadF := float64(spread)
	rightX := leftX + drawW
	botY := topY + drawH
	xLeftStart := maxInt(0, int(math.Floor(leftX))-spread)
	xLeftEnd := minInt(outW, int(math.Floor(leftX)))
	xRightStart := maxInt(0, int(math.Ceil(rightX)))
	xRightEnd := minInt(outW, int(math.Ceil(rightX))+spread)
	sy0 := maxInt(0, int(math.Floor(topY-spreadF*0.5)))
	sy1 := minInt(outH, int(math.Ceil(botY+spreadF)))
	if sy1 <= sy0 || drawW <= 0 {
		return
	}
	for sy := sy0; sy < sy1; sy++ {
		yf := float64(sy) + 0.5
		vFade := 1.0
		if yf < topY {
			vFade = math.Max(0, 1.0-(topY-yf)/(spreadF*0.6))
		} else if yf > botY {
			vFade = math.Max(0, 1.0-(yf-botY)/spreadF)
		}
		if vFade <= 0.002 {
			continue
		}
		for lx := xLeftStart; lx < xLeftEnd; lx++ {
			dist := leftX - (float64(lx) + 0.5)
			if dist <= 0 || dist >= spreadF {
				continue
			}
			fall := (1.0 - dist/spreadF) * vFade
			mul := uint32(math.Round(256.0 * (1.0 - 0.52*fall*fall)))
			li := (sy*outW + lx) * 3
			dst[li] = uint8((uint32(dst[li])*mul + 128) >> 8)
			dst[li+1] = uint8((uint32(dst[li+1])*mul + 128) >> 8)
			dst[li+2] = uint8((uint32(dst[li+2])*mul + 128) >> 8)
		}
		for rx := xRightStart; rx < xRightEnd; rx++ {
			dist := (float64(rx) + 0.5) - rightX
			if dist <= 0 || dist >= spreadF {
				continue
			}
			fall := (1.0 - dist/spreadF) * vFade
			mul := uint32(math.Round(256.0 * (1.0 - 0.52*fall*fall)))
			ri := (sy*outW + rx) * 3
			dst[ri] = uint8((uint32(dst[ri])*mul + 128) >> 8)
			dst[ri+1] = uint8((uint32(dst[ri+1])*mul + 128) >> 8)
			dst[ri+2] = uint8((uint32(dst[ri+2])*mul + 128) >> 8)
		}
	}
	botStart := maxInt(0, int(math.Floor(botY)))
	botEnd := minInt(outH, int(math.Ceil(botY+spreadF)))
	xStart := maxInt(0, int(math.Floor(leftX)))
	xEnd := minInt(outW, int(math.Ceil(rightX)))
	for sy := botStart; sy < botEnd; sy++ {
		dist := (float64(sy) + 0.5) - botY
		if dist <= 0 || dist >= spreadF {
			continue
		}
		fall := 1.0 - dist/spreadF
		mul := uint32(math.Round(256.0 * (1.0 - 0.48*fall*fall)))
		for x := xStart; x < xEnd; x++ {
			idx := (sy*outW + x) * 3
			dst[idx] = uint8((uint32(dst[idx])*mul + 128) >> 8)
			dst[idx+1] = uint8((uint32(dst[idx+1])*mul + 128) >> 8)
			dst[idx+2] = uint8((uint32(dst[idx+2])*mul + 128) >> 8)
		}
	}
}

// blitScaledCardSubpixel blits ps.cardRGB at continuous floating-point rect (drawX0, drawTopY, drawW, drawH).
// When pixel-locked horizontally (drawW == cardW, drawH == cardH, integer drawX0), it uses a 1D 4-tap
// Mitchell-Netravali vertical cubic filter with interpolated rowLights and +128 fixed-point rounding,
// eliminating both horizontal text shimmer and vertical bilinear blur-pulse jitter (#359).
func blitScaledCardSubpixel(
	dst []byte,
	outW, outH int,
	ps preparedVideoShot,
	drawX0, drawTopY, drawW, drawH float64,
	rowLights []cardRowLight,
) {
	if len(ps.cardRGB) == 0 || drawW < 2 || drawH < 2 {
		return
	}
	if drawX0 > 1.0 {
		drawCardDropShadow(dst, outW, outH, drawX0, drawTopY, drawW, drawH)
	}

	screenXStart := maxInt(0, int(math.Floor(drawX0)))
	screenXEnd := minInt(outW, int(math.Ceil(drawX0+drawW)))
	screenYStart := maxInt(0, int(math.Floor(drawTopY)))
	screenYEnd := minInt(outH, int(math.Ceil(drawTopY+drawH)))
	if screenXEnd <= screenXStart || screenYEnd <= screenYStart {
		return
	}

	cardStride := ps.cardW * 3
	maxSrcY := ps.cardH - 1

	// Fast, zero-shimmer 1:1 horizontal path with 4-tap Mitchell-Netravali vertical cubic resampling
	if math.Abs(drawW-float64(ps.cardW)) < 1e-4 &&
		math.Abs(drawH-float64(ps.cardH)) < 1e-4 &&
		math.Abs(drawX0-math.Round(drawX0)) < 1e-4 {
		x0 := int(math.Round(drawX0))
		visStartX := maxInt(0, x0)
		visEndX := minInt(outW, x0+ps.cardW)
		if visEndX <= visStartX {
			return
		}
		srcByteOff := (visStartX - x0) * 3
		spanBytes := (visEndX - visStartX) * 3

		for sy := screenYStart; sy < screenYEnd; sy++ {
			relY := (float64(sy) + 0.5) - drawTopY
			edgeY := 256
			if relY < 0.5 {
				edgeY = maxInt(0, minInt(256, int(math.Round((relY+0.5)*256.0))))
			} else if relY > drawH-0.5 {
				edgeY = maxInt(0, minInt(256, int(math.Round((drawH-relY+0.5)*256.0))))
			}
			if edgeY <= 0 {
				continue
			}

			cy := relY - 0.5
			if cy < 0 {
				cy = 0
			} else if cy > float64(maxSrcY) {
				cy = float64(maxSrcY)
			}
			iyBase := int(math.Floor(cy))
			frac := cy - float64(iyBase)

			iyM1 := maxInt(0, iyBase-1)
			iy0 := minInt(maxSrcY, maxInt(0, iyBase))
			iy1 := minInt(maxSrcY, iyBase+1)
			iy2 := minInt(maxSrcY, iyBase+2)

			wM1 := int32(math.Round(mitchellNetravaliWeight(frac+1.0) * 256.0))
			w0 := int32(math.Round(mitchellNetravaliWeight(frac) * 256.0))
			w1 := int32(math.Round(mitchellNetravaliWeight(1.0-frac) * 256.0))
			w2 := int32(math.Round(mitchellNetravaliWeight(2.0-frac) * 256.0))
			w0 += 256 - (wM1 + w0 + w1 + w2)

			wyL := uint32(math.Round(frac * 256.0))
			wyLInv := 256 - wyL
			lt0 := rowLights[iy0]
			lt1 := rowLights[iy1]
			lr := (lt0.r*wyLInv + lt1.r*wyL + 128) >> 8
			lg := (lt0.g*wyLInv + lt1.g*wyL + 128) >> 8
			lb := (lt0.b*wyLInv + lt1.b*wyL + 128) >> 8

			rM1 := ps.cardRGB[iyM1*cardStride+srcByteOff:]
			r0 := ps.cardRGB[iy0*cardStride+srcByteOff:]
			r1 := ps.cardRGB[iy1*cardStride+srcByteOff:]
			r2 := ps.cardRGB[iy2*cardStride+srcByteOff:]
			dstRow := dst[(sy*outW+visStartX)*3:]

			if edgeY >= 256 {
				for di := 0; di < spanBytes; di += 3 {
					vr := (wM1*int32(rM1[di]) + w0*int32(r0[di]) + w1*int32(r1[di]) + w2*int32(r2[di]) + 128) >> 8
					if vr < 0 {
						vr = 0
					} else if vr > 255 {
						vr = 255
					}
					rv := (uint32(vr)*lr + 128) >> 8
					if rv > 255 {
						rv = 255
					}

					vg := (wM1*int32(rM1[di+1]) + w0*int32(r0[di+1]) + w1*int32(r1[di+1]) + w2*int32(r2[di+1]) + 128) >> 8
					if vg < 0 {
						vg = 0
					} else if vg > 255 {
						vg = 255
					}
					gv := (uint32(vg)*lg + 128) >> 8
					if gv > 255 {
						gv = 255
					}

					vb := (wM1*int32(rM1[di+2]) + w0*int32(r0[di+2]) + w1*int32(r1[di+2]) + w2*int32(r2[di+2]) + 128) >> 8
					if vb < 0 {
						vb = 0
					} else if vb > 255 {
						vb = 255
					}
					bv := (uint32(vb)*lb + 128) >> 8
					if bv > 255 {
						bv = 255
					}

					dstRow[di] = uint8(rv)
					dstRow[di+1] = uint8(gv)
					dstRow[di+2] = uint8(bv)
				}
			} else {
				ea := uint32(edgeY)
				eaInv := 256 - ea
				for di := 0; di < spanBytes; di += 3 {
					vr := (wM1*int32(rM1[di]) + w0*int32(r0[di]) + w1*int32(r1[di]) + w2*int32(r2[di]) + 128) >> 8
					if vr < 0 {
						vr = 0
					} else if vr > 255 {
						vr = 255
					}
					rv := (uint32(vr)*lr + 128) >> 8
					if rv > 255 {
						rv = 255
					}

					vg := (wM1*int32(rM1[di+1]) + w0*int32(r0[di+1]) + w1*int32(r1[di+1]) + w2*int32(r2[di+1]) + 128) >> 8
					if vg < 0 {
						vg = 0
					} else if vg > 255 {
						vg = 255
					}
					gv := (uint32(vg)*lg + 128) >> 8
					if gv > 255 {
						gv = 255
					}

					vb := (wM1*int32(rM1[di+2]) + w0*int32(r0[di+2]) + w1*int32(r1[di+2]) + w2*int32(r2[di+2]) + 128) >> 8
					if vb < 0 {
						vb = 0
					} else if vb > 255 {
						vb = 255
					}
					bv := (uint32(vb)*lb + 128) >> 8
					if bv > 255 {
						bv = 255
					}

					dstRow[di] = uint8((uint32(dstRow[di])*eaInv + rv*ea + 128) >> 8)
					dstRow[di+1] = uint8((uint32(dstRow[di+1])*eaInv + gv*ea + 128) >> 8)
					dstRow[di+2] = uint8((uint32(dstRow[di+2])*eaInv + bv*ea + 128) >> 8)
				}
			}
		}
		return
	}

	spanW := screenXEnd - screenXStart
	maxSrcX := ps.cardW - 1
	scaleX := float64(ps.cardW) / drawW
	scaleY := float64(ps.cardH) / drawH

	type xSample struct {
		off0  int
		off1  int
		wx    uint32
		wxInv uint32
		edgeA uint32
	}
	xTab := make([]xSample, spanW)
	for i := 0; i < spanW; i++ {
		sx := screenXStart + i
		relX := (float64(sx) + 0.5) - drawX0
		edge := 256
		if relX < 0.5 {
			edge = maxInt(0, minInt(256, int(math.Round((relX+0.5)*256.0))))
		} else if relX > drawW-0.5 {
			edge = maxInt(0, minInt(256, int(math.Round((drawW-relX+0.5)*256.0))))
		}
		cx := relX*scaleX - 0.5
		if cx < 0 {
			cx = 0
		} else if cx > float64(maxSrcX) {
			cx = float64(maxSrcX)
		}
		ix0 := int(cx)
		if ix0 > maxSrcX {
			ix0 = maxSrcX
		}
		ix1 := minInt(maxSrcX, ix0+1)
		wx := uint32(math.Round((cx - float64(ix0)) * 256.0))
		xTab[i] = xSample{
			off0:  ix0 * 3,
			off1:  ix1 * 3,
			wx:    wx,
			wxInv: 256 - wx,
			edgeA: uint32(edge),
		}
	}

	for sy := screenYStart; sy < screenYEnd; sy++ {
		relY := (float64(sy) + 0.5) - drawTopY
		edgeY := 256
		if relY < 0.5 {
			edgeY = maxInt(0, minInt(256, int(math.Round((relY+0.5)*256.0))))
		} else if relY > drawH-0.5 {
			edgeY = maxInt(0, minInt(256, int(math.Round((drawH-relY+0.5)*256.0))))
		}
		if edgeY <= 0 {
			continue
		}

		cy := relY*scaleY - 0.5
		if cy < 0 {
			cy = 0
		} else if cy > float64(maxSrcY) {
			cy = float64(maxSrcY)
		}
		iy0 := int(cy)
		if iy0 > maxSrcY {
			iy0 = maxSrcY
		}
		iy1 := minInt(maxSrcY, iy0+1)
		wy := uint32(math.Round((cy - float64(iy0)) * 256.0))
		wyInv := 256 - wy

		lt0 := rowLights[iy0]
		lt1 := rowLights[iy1]
		lr := (lt0.r*wyInv + lt1.r*wy + 128) >> 8
		lg := (lt0.g*wyInv + lt1.g*wy + 128) >> 8
		lb := (lt0.b*wyInv + lt1.b*wy + 128) >> 8
		srcRow0 := ps.cardRGB[iy0*cardStride:]
		srcRow1 := ps.cardRGB[iy1*cardStride:]
		dstRow := dst[(sy*outW+screenXStart)*3:]

		ey := uint32(edgeY)
		for i := 0; i < spanW; i++ {
			xs := xTab[i]
			ea := (ey*xs.edgeA + 128) >> 8
			if ea == 0 {
				continue
			}

			r0 := (uint32(srcRow0[xs.off0])*xs.wxInv + uint32(srcRow0[xs.off1])*xs.wx + 128) >> 8
			r1 := (uint32(srcRow1[xs.off0])*xs.wxInv + uint32(srcRow1[xs.off1])*xs.wx + 128) >> 8
			rv := (((r0*wyInv+r1*wy+128)>>8)*lr + 128) >> 8
			if rv > 255 {
				rv = 255
			}

			g0 := (uint32(srcRow0[xs.off0+1])*xs.wxInv + uint32(srcRow0[xs.off1+1])*xs.wx + 128) >> 8
			g1 := (uint32(srcRow1[xs.off0+1])*xs.wxInv + uint32(srcRow1[xs.off1+1])*xs.wx + 128) >> 8
			gv := (((g0*wyInv+g1*wy+128)>>8)*lg + 128) >> 8
			if gv > 255 {
				gv = 255
			}

			b0 := (uint32(srcRow0[xs.off0+2])*xs.wxInv + uint32(srcRow0[xs.off1+2])*xs.wx + 128) >> 8
			b1 := (uint32(srcRow1[xs.off0+2])*xs.wxInv + uint32(srcRow1[xs.off1+2])*xs.wx + 128) >> 8
			bv := (((b0*wyInv+b1*wy+128)>>8)*lb + 128) >> 8
			if bv > 255 {
				bv = 255
			}

			di := i * 3
			if ea >= 256 {
				dstRow[di] = uint8(rv)
				dstRow[di+1] = uint8(gv)
				dstRow[di+2] = uint8(bv)
			} else {
				eaInv := 256 - ea
				dstRow[di] = uint8((uint32(dstRow[di])*eaInv + rv*ea + 128) >> 8)
				dstRow[di+1] = uint8((uint32(dstRow[di+1])*eaInv + gv*ea + 128) >> 8)
				dstRow[di+2] = uint8((uint32(dstRow[di+2])*eaInv + bv*ea + 128) >> 8)
			}
		}
	}
}

func drawRibbonSeamDivider(dst []byte, outW, outH int, seamCenterY float64) {
	sy := int(math.Round(seamCenterY))
	if sy < 2 || sy >= outH-2 {
		return
	}
	lineHalf := int(float64(outW) * 0.18)
	cx := outW / 2
	for x := cx - lineHalf; x <= cx+lineHalf; x++ {
		dist := math.Abs(float64(x-cx)) / float64(lineHalf)
		alpha := uint32((1.0 - dist) * 86.0)
		inv := 256 - alpha
		idx := (sy*outW + x) * 3
		dst[idx] = uint8((uint32(dst[idx])*inv + 234*alpha) >> 8)
		dst[idx+1] = uint8((uint32(dst[idx+1])*inv + 210*alpha) >> 8)
		dst[idx+2] = uint8((uint32(dst[idx+2])*inv + 180*alpha) >> 8)
	}
}

// renderSingleStagePage renders one clean floating comic page onto dst with opposite-plane
// backdrop parallax, 2.5D breathing scale, vertical reading glide, warm spotlight, and particles!
func renderSingleStagePage(
	dst []byte,
	outW, outH int,
	ps preparedVideoShot,
	presentationMode string,
	hasSubtitles bool,
	readU float64,
	tMsFloat float64,
	impactShiftY float64,
) {
	drawX0, drawTopY, drawW, drawH := computeShotStagePose(ps, outW, outH, presentationMode, hasSubtitles, readU, impactShiftY)
	blitParallaxBackdrop(dst, ps.backdrop, outW, outH, (0.5-readU)*float64(outH)*0.75)
	lights := buildCardRowLight(ps, tMsFloat)
	blitScaledCardSubpixel(dst, outW, outH, ps, drawX0, drawTopY, drawW, drawH, lights)
	renderLivingAtmosphereOverlay(dst, outW, outH, 0, 0, outW, outH, ps.shot.Atmosphere, tMsFloat, ps.shot.Index)
}

func blendDualShotTransition(dst, bufA, bufB []byte, outW, outH int, mode string, u float64) {
	if u <= 0.001 {
		copy(dst, bufA)
		return
	}
	if u >= 0.999 {
		copy(dst, bufB)
		return
	}

	switch mode {
	case "page_curl":
		// 3D cylindrical comic-book page curl from bottom-right toward top-left with paper underside flap & fold shadow!
		p := easeInOutQuint(u)
		maxDiag := float64(outW) + float64(outH)*0.82
		curlLine := maxDiag * (1.0 - p)
		shadowSpan := float64(outW) * 0.085
		flapSpan := float64(outW) * 0.075

		for y := 0; y < outH; y++ {
			rowOff := y * outW * 3
			yf := float64(y) * 0.82
			for x := 0; x < outW; x++ {
				diag := float64(x) + yf
				idx := rowOff + x*3
				if diag >= curlLine {
					// Unveiled next page B with soft cast shadow right beneath the curling sheet
					dist := diag - curlLine
					shade := uint32(256)
					if dist < shadowSpan {
						s := dist / shadowSpan
						shade = uint32(158.0 + 98.0*s*s)
					}
					dst[idx] = uint8((uint32(bufB[idx]) * shade) >> 8)
					dst[idx+1] = uint8((uint32(bufB[idx+1]) * shade) >> 8)
					dst[idx+2] = uint8((uint32(bufB[idx+2]) * shade) >> 8)
				} else {
					dist := curlLine - diag
					if dist < flapSpan {
						// Cylindrical rolled antique-paper underside (specular crest -> soft inner crease)
						t := dist / flapSpan // 0 at leading edge -> 1 at crease
						cyl := math.Sin(t * math.Pi)
						paperMix := uint32((0.55 + 0.36*cyl) * 256.0)
						inv := 256 - paperMix
						pr := uint32(236.0 + 18.0*cyl)
						pg := uint32(224.0 + 18.0*cyl)
						pb := uint32(204.0 + 16.0*cyl)
						dst[idx] = uint8((uint32(bufA[idx])*inv + pr*paperMix) >> 8)
						dst[idx+1] = uint8((uint32(bufA[idx+1])*inv + pg*paperMix) >> 8)
						dst[idx+2] = uint8((uint32(bufA[idx+2])*inv + pb*paperMix) >> 8)
					} else {
						dst[idx] = bufA[idx]
						dst[idx+1] = bufA[idx+1]
						dst[idx+2] = bufA[idx+2]
					}
				}
			}
		}

	case "comic_slash":
		// Signature manga diagonal ink-border + opposite-direction kinetic slide (zero neighbor duplication)!
		p := easeInOutQuint(u)
		maxProj := float64(outW) + float64(outH)*0.34 + 60.0
		slashPos := p*maxProj - 30.0
		inkHalf := 4.5
		gleamWidth := 28.0
		shiftA := int(math.Round(p * 26.0))
		shiftB := int(math.Round((1.0 - p) * 26.0))

		for y := 0; y < outH; y++ {
			rowOff := y * outW * 3
			ySkew := float64(y) * 0.34
			ya := maxInt(0, y-shiftA/3)
			yb := minInt(outH-1, y+shiftB/3)
			for x := 0; x < outW; x++ {
				proj := float64(x) + ySkew
				idx := rowOff + x*3
				diff := slashPos - proj
				if math.Abs(diff) <= inkHalf {
					dst[idx] = 20
					dst[idx+1] = 18
					dst[idx+2] = 22
				} else if diff > inkHalf {
					xb := minInt(outW-1, x+shiftB)
					bi := (yb*outW + xb) * 3
					if diff < inkHalf+gleamWidth {
						g := 1.0 - (diff-inkHalf)/gleamWidth
						ga := uint32(g * g * 140.0)
						inv := 256 - ga
						dst[idx] = uint8((uint32(bufB[bi])*inv + 252*ga) >> 8)
						dst[idx+1] = uint8((uint32(bufB[bi+1])*inv + 245*ga) >> 8)
						dst[idx+2] = uint8((uint32(bufB[bi+2])*inv + 230*ga) >> 8)
					} else {
						dst[idx] = bufB[bi]
						dst[idx+1] = bufB[bi+1]
						dst[idx+2] = bufB[bi+2]
					}
				} else {
					xa := maxInt(0, x-shiftA)
					ai := (ya*outW + xa) * 3
					dst[idx] = bufA[ai]
					dst[idx+1] = bufA[ai+1]
					dst[idx+2] = bufA[ai+2]
				}
			}
		}

	case "flash_cut":
		// Dramatic climax transition: tension flash peaks at u=0.36, snapping cleanly into Shot B as warm flash decays
		if u < 0.36 {
			f := easeInOutCubic(u / 0.36)
			copy(dst, bufA)
			tintCrossTransition(dst, f*0.58, color.RGBA{R: 252, G: 246, B: 235})
		} else {
			decay := 1.0 - easeInOutCubic((u-0.36)/0.64)
			copy(dst, bufB)
			tintCrossTransition(dst, decay*0.58, color.RGBA{R: 252, G: 246, B: 235})
		}

	default: // "ink_dissolve" — organic luminance-guided ink dissolve (dark ink lines emerge first!)
		p := easeInOutCubic(u)
		for i := 0; i+2 < len(dst); i += 3 {
			lumB := (uint32(bufB[i])*77 + uint32(bufB[i+1])*150 + uint32(bufB[i+2])*29) >> 8
			inkBias := (1.0 - float64(lumB)/255.0) * 0.28
			alpha := math.Max(0.0, math.Min(1.0, p*1.28-0.28+inkBias))
			wb := uint32(alpha * 256.0)
			wa := 256 - wb
			dst[i] = uint8((uint32(bufA[i])*wa + uint32(bufB[i])*wb) >> 8)
			dst[i+1] = uint8((uint32(bufA[i+1])*wa + uint32(bufB[i+1])*wb) >> 8)
			dst[i+2] = uint8((uint32(bufA[i+2])*wa + uint32(bufB[i+2])*wb) >> 8)
		}
	}
}

// renderSingleFrameRGB24 renders one exact 60fps frame at floating-point timestamp tMsFloat
// with zero arbitrary cropping, zero horizontal panning, sub-pixel vertical Webtoon scrolling,
// progressive horizontal reading spotlight, and dual-buffer cinema transitions (#342).
// blitParallaxBackdrop copies bg into dst with linearly-interpolated vertical parallax
// so the atmospheric stage never stair-steps row-by-row behind the gliding comic page (#359).
func blitParallaxBackdrop(dst, bg []byte, outW, outH int, camCenterY float64) {
	if len(bg) != outW*outH*3 || outH < 8 {
		copy(dst, bg)
		return
	}
	maxShift := float64(outH) * 0.08
	shift := math.Tanh(camCenterY/float64(maxInt(1, outH*4))) * maxShift
	rowBytes := outW * 3
	maxY := outH - 1
	for y := 0; y < outH; y++ {
		sy := float64(y)*0.86 + float64(outH)*0.07 + shift
		if sy < 0 {
			sy = 0
		} else if sy > float64(maxY) {
			sy = float64(maxY)
		}
		y0 := int(sy)
		y1 := minInt(maxY, y0+1)
		wy := uint32(math.Round((sy - float64(y0)) * 256.0))
		dstRow := dst[y*rowBytes : (y+1)*rowBytes]
		if wy == 0 || y0 == y1 {
			copy(dstRow, bg[y0*rowBytes:(y0+1)*rowBytes])
			continue
		}
		wyInv := 256 - wy
		r0 := bg[y0*rowBytes : (y0+1)*rowBytes]
		r1 := bg[y1*rowBytes : (y1+1)*rowBytes]
		for i := 0; i < rowBytes; i++ {
			dstRow[i] = uint8((uint32(r0[i])*wyInv + uint32(r1[i])*wy + 128) >> 8)
		}
	}
}

func renderSingleFrameRGB24(
	dst, scratchA, scratchB []byte,
	outW, outH int,
	shots []preparedVideoShot,
	seamGapPx float64,
	presentationMode string,
	hasSubtitles bool,
	tMsFloat float64,
	audioImpact float32,
	totalDurMs int,
) {
	if len(shots) == 0 {
		return
	}

	activeIdx := len(shots) - 1
	for i, ps := range shots {
		if tMsFloat < float64(ps.shot.EndMs) || i == len(shots)-1 {
			activeIdx = i
			break
		}
	}
	cur := shots[activeIdx]
	shotStart := float64(cur.shot.StartMs)
	shotDur := math.Max(1.0, float64(cur.shot.DurationMs))
	localMs := math.Max(0, math.Min(shotDur, tMsFloat-shotStart))
	transMs := shotTransitionDurMs(cur.shot.DurationMs)
	hasNext := activeIdx+1 < len(shots)

	// Check if we are inside the cross-shot transition window into shots[activeIdx+1]
	inTransition := hasNext && localMs >= (shotDur-transMs)
	transU := 0.0
	nextTransition := ""
	if inTransition {
		transU = math.Max(0, math.Min(1.0, (localMs-(shotDur-transMs))/transMs))
		nextTransition = shots[activeIdx+1].transition
	}

	readSpanMs := shotDur
	if hasNext {
		readSpanMs = math.Max(100.0, shotDur-transMs)
	}
	readU := math.Min(1.0, localMs/readSpanMs)

	// Zero sinusoidal camera vibration on narration plosives (#359): keep stage motion strictly C1-smooth!
	impactShiftY := 0.0

	if !inTransition {
		// Clean 2.5D Cinema Stage: ZERO chopped neighbor pages cluttering top/bottom!
		renderSingleStagePage(dst, outW, outH, cur, presentationMode, hasSubtitles, readU, tMsFloat, impactShiftY)
	} else {
		nxt := shots[activeIdx+1]
		if nextTransition == "scroll_glide" && presentationMode != "page_spotlight" {
			// Seamless C1-continuous Webtoon Vertical Scroll:
			// cur exits smoothly upward from its exact end pose while nxt glides upward from off-screen into its exact start pose!
			glideE := easeInOutQuint(transU)
			blendBackdrops(scratchA, cur.backdrop, nxt.backdrop, glideE)
			blitParallaxBackdrop(dst, scratchA, outW, outH, (0.5-glideE)*float64(outH)*1.1)

			curX0, curEndTopY, curW, curH := computeShotStagePose(cur, outW, outH, presentationMode, hasSubtitles, 1.0, 0)
			nxtX0, nxtStartTopY, nxtW, nxtH := computeShotStagePose(nxt, outW, outH, presentationMode, hasSubtitles, 0.0, 0)

			scrollDist := math.Max(curEndTopY+curH+28.0, (float64(outH)+28.0)-nxtStartTopY)
			curTopY := curEndTopY - scrollDist*glideE
			nxtTopY := nxtStartTopY + scrollDist*(1.0-glideE)

			curLights := buildCardRowLight(cur, tMsFloat)
			nxtLights := buildCardRowLight(nxt, float64(nxt.shot.StartMs))
			blitScaledCardSubpixel(dst, outW, outH, cur, curX0, curTopY, curW, curH, curLights)
			blitScaledCardSubpixel(dst, outW, outH, nxt, nxtX0, nxtTopY, nxtW, nxtH, nxtLights)

			seamY := ((curTopY + curH) + nxtTopY) * 0.5
			drawRibbonSeamDivider(dst, outW, outH, seamY)

			atmosOwner := cur
			atmosIdx := activeIdx
			if glideE >= 0.5 {
				atmosOwner = nxt
				atmosIdx = activeIdx + 1
			}
			renderLivingAtmosphereOverlay(dst, outW, outH, 0, 0, outW, outH, atmosOwner.shot.Atmosphere, tMsFloat, atmosIdx)
		} else {
			// Dual-buffer cinema transition (page_curl / comic_slash / ink_dissolve / flash_cut):
			// Each buffer holds ONLY its own clean page -> ZERO duplicate bubble ghosting!
			renderSingleStagePage(scratchA, outW, outH, cur, presentationMode, hasSubtitles, 1.0, tMsFloat, 0)
			renderSingleStagePage(scratchB, outW, outH, nxt, presentationMode, hasSubtitles, 0.0, float64(nxt.shot.StartMs), 0)
			blendDualShotTransition(dst, scratchA, scratchB, outW, outH, nextTransition, transU)
		}
	}

	if cur.shot.ImpactFlash && audioImpact > 0.72 && !inTransition {
		tintCrossTransition(dst, float64(audioImpact-0.72)*0.18, color.RGBA{R: 252, G: 245, B: 232})
	}

	// Opening 320ms ink fade-in & closing 850ms cliffhanger dim-out
	if activeIdx == 0 && tMsFloat < 320.0 {
		u := 1.0 - easeInOutCubic(tMsFloat/320.0)
		tintCrossTransition(dst, u*0.65, color.RGBA{R: 10, G: 10, B: 14})
	}
	if activeIdx == len(shots)-1 && totalDurMs > 1400 && tMsFloat > float64(totalDurMs)-850.0 {
		u := easeInOutCubic((tMsFloat - (float64(totalDurMs) - 850.0)) / 850.0)
		tintCrossTransition(dst, u*0.58, color.RGBA{R: 8, G: 8, B: 12})
	}
}

func tintCrossTransition(dst []byte, alpha float64, c color.RGBA) {
	if alpha <= 0.005 {
		return
	}
	a := uint32(math.Min(255, alpha*256))
	inv := 256 - a
	cr, cg, cb := uint32(c.R)*a, uint32(c.G)*a, uint32(c.B)*a
	for i := 0; i+2 < len(dst); i += 3 {
		dst[i] = uint8((uint32(dst[i])*inv + cr) >> 8)
		dst[i+1] = uint8((uint32(dst[i+1])*inv + cg) >> 8)
		dst[i+2] = uint8((uint32(dst[i+2])*inv + cb) >> 8)
	}
}

func blendDisc(dst []byte, outW, outH int, cx, cy, radius float64, r, g, b uint8, alpha float64) {
	if alpha <= 0.01 || radius < 0.5 {
		return
	}
	x0 := maxInt(0, int(cx-radius-1))
	x1 := minInt(outW-1, int(cx+radius+1))
	y0 := maxInt(0, int(cy-radius-1))
	y1 := minInt(outH-1, int(cy+radius+1))
	rSq := radius * radius
	for y := y0; y <= y1; y++ {
		dy := float64(y) - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) - cx
			dSq := dx*dx + dy*dy
			if dSq > rSq {
				continue
			}
			falloff := 1.0 - dSq/rSq
			a := uint32(math.Min(255, alpha*falloff*256))
			inv := 256 - a
			idx := (y*outW + x) * 3
			dst[idx] = uint8((uint32(dst[idx])*inv + uint32(r)*a) >> 8)
			dst[idx+1] = uint8((uint32(dst[idx+1])*inv + uint32(g)*a) >> 8)
			dst[idx+2] = uint8((uint32(dst[idx+2])*inv + uint32(b)*a) >> 8)
		}
	}
}

func renderLivingAtmosphereOverlay(dst []byte, outW, outH, sx0, sy0, sw, sh int, mode string, tMsFloat float64, seed int) {
	if mode == "" || mode == "none" || sw <= 0 || sh <= 0 {
		return
	}
	t := tMsFloat / 1000.0
	hash := func(i int) float64 {
		h := uint32(i*747796405 + seed*2891336453 + 1013904223)
		h = ((h >> ((h >> 28) + 4)) ^ h) * 277803737
		h = (h >> 22) ^ h
		return float64(h&0xFFFF) / 65535.0
	}

	switch mode {
	case "snow":
		for i := 0; i < 46; i++ {
			speedY := 85.0 + hash(i*3+1)*115.0
			driftAmp := 16.0 + hash(i*3+2)*22.0
			rad := 2.0 + hash(i*5)*3.4
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)+math.Sin(t*1.2+float64(i))*driftAmp+float64(sw), float64(sw))
			py := float64(sy0) + math.Mod(hash(i*7)*float64(sh)+t*speedY, float64(sh))
			blendDisc(dst, outW, outH, px, py, rad, 248, 250, 255, 0.44)
		}
	case "rain":
		for i := 0; i < 58; i++ {
			speedY := 640.0 + hash(i*3)*340.0
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)-t*110.0+float64(sw)*10, float64(sw))
			py := float64(sy0) + math.Mod(hash(i*5)*float64(sh)+t*speedY, float64(sh))
			length := int(20 + hash(i*9)*20)
			for s := 0; s < length; s++ {
				rx := int(px) - s/4
				ry := int(py) + s
				if rx < sx0 || rx >= sx0+sw || ry < sy0 || ry >= sy0+sh {
					continue
				}
				idx := (ry*outW + rx) * 3
				dst[idx] = uint8((uint32(dst[idx])*214 + 210*42) >> 8)
				dst[idx+1] = uint8((uint32(dst[idx+1])*214 + 225*42) >> 8)
				dst[idx+2] = uint8((uint32(dst[idx+2])*214 + 245*42) >> 8)
			}
		}
	case "embers":
		for i := 0; i < 36; i++ {
			speedY := 68.0 + hash(i*3)*98.0
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)+math.Sin(t*1.9+float64(i))*22.0+float64(sw), float64(sw))
			py := float64(sy0+sh) - math.Mod(hash(i*11)*float64(sh)+t*speedY, float64(sh))
			rad := 1.9 + hash(i*13)*3.0
			flicker := 0.34 + 0.30*math.Sin(t*5.8+float64(i))
			blendDisc(dst, outW, outH, px, py, rad, 255, uint8(135+hash(i*2)*85), 48, flicker)
		}
	case "candle":
		flick := 0.035 + 0.02*math.Sin(t*4.6) + 0.01*math.Sin(t*9.8)
		blendDisc(dst, outW, outH, float64(sx0+sw/2), float64(sy0+sh/2), float64(sw)*0.52, 255, 198, 128, flick)
		for i := 0; i < 20; i++ {
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)+math.Sin(t*0.75+float64(i))*20.0+float64(sw), float64(sw))
			py := float64(sy0+sh) - math.Mod(hash(i*5)*float64(sh)+t*24.0, float64(sh))
			blendDisc(dst, outW, outH, px, py, 2.2+hash(i*9)*2.0, 255, 226, 168, 0.28)
		}
	default: // dust
		for i := 0; i < 22; i++ {
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)+t*(10.0+hash(i*3)*15.0), float64(sw))
			py := float64(sy0) + math.Mod(hash(i*7)*float64(sh)+math.Sin(t*0.85+float64(i))*18.0+float64(sh), float64(sh))
			blendDisc(dst, outW, outH, px, py, 1.9+hash(i*11)*2.2, 250, 242, 224, 0.25)
		}
	}
}

// renderMotionComicMP4 encodes a complete 1080x1920 @ 60fps H.264 + AAC .mp4 video
// (and optional external .srt) from a NovelVideoTimeline (#342).
func renderMotionComicMP4(
	ctx context.Context,
	workDir string,
	outMP4Path string,
	outSRTPath string,
	tl *NovelVideoTimeline,
	onProgress func(pct int, stage string),
) error {
	if err := ensureFFmpeg(ctx); err != nil {
		return fmt.Errorf("未检测到本机 ffmpeg，无法压制 MP4 视频：%w", err)
	}
	ff, err := resolveExternalMediaTool("ffmpeg")
	if err != nil {
		return fmt.Errorf("FFmpeg 安装后仍不可用：%w", err)
	}
	if len(tl.Shots) == 0 {
		return fmt.Errorf("视频时间轴中没有可用分镜")
	}
	if tl.MasterAudioPath == "" || tl.TotalDurationMs <= 0 {
		return fmt.Errorf("请先完成多角色配音与音轨混音")
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outMP4Path), 0o755); err != nil {
		return err
	}

	cfg := NormalizeNovelVideoConfig(tl.Config)
	outW := cfg.Width
	outH := cfg.Height
	fps := cfg.FPS
	hasSubtitles := cfg.SubtitleStyle != "none"

	if onProgress != nil {
		onProgress(12, "正在准备分镜和转场…")
	}

	seamGapPx := math.Round(float64(outH) * 0.032)
	ribbonCursorY := 0.0
	prepared := make([]preparedVideoShot, 0, len(tl.Shots))

	for idx, sh := range tl.Shots {
		rgba, lErr := loadSlideRGBA(sh.ImagePath)
		if lErr != nil {
			if tl.ScriptMedia != nil {
				return fmt.Errorf("第 %d 页图片读取失败，请检查后重试", idx+1)
			}
			continue
		}
		cardW, cardH, cardX0 := computeCardDimensions(rgba.Bounds().Dx(), rgba.Bounds().Dy(), outW, outH, cfg.PresentationMode, hasSubtitles)
		bands := sh.ReadingBands
		if len(bands) == 0 {
			bands = detectHorizontalReadingBands(rgba, sh.Layout, sh.Role)
		}
		spotMode := strings.ToLower(strings.TrimSpace(sh.SpotlightMode))
		if spotMode == "" {
			spotMode = cfg.SpotlightMode
		}
		trans := canonicalizeShotTransition(sh.CameraPreset, cfg.PresentationMode, idx)

		ps := preparedVideoShot{
			shot:          sh,
			transition:    trans,
			spotlightMode: spotMode,
			bands:         bands,
			cardW:         cardW,
			cardH:         cardH,
			cardX0:        cardX0,
			cardRGB:       resampleCardRGB24(rgba, cardW, cardH),
			backdrop:      buildMoodBackdropRGB(rgba, outW, outH),
			ribbonTopY:    ribbonCursorY,
			ribbonBotY:    ribbonCursorY + float64(cardH),
		}
		ribbonCursorY = ps.ribbonBotY + seamGapPx
		prepared = append(prepared, ps)
	}
	if len(prepared) == 0 {
		return fmt.Errorf("无法读取任何已完成的分镜图片文件")
	}

	// Export companion .srt alongside MP4; only burn ASS subtitles onto video when SubtitleStyle != "none"!
	srtContent := buildSRTContent(tl.Subtitles)
	if outSRTPath != "" && srtContent != "" {
		_ = os.WriteFile(outSRTPath, []byte(srtContent), 0o644)
	}
	hasASS := false
	if hasSubtitles {
		assContent := buildASSContent(outW, outH, tl.OpeningHookText, tl.Subtitles, cfg.SubtitleStyle)
		if assContent != "" {
			assPath := filepath.Join(workDir, "subtitles.ass")
			if wErr := os.WriteFile(assPath, []byte(assContent), 0o644); wErr == nil {
				hasASS = true
			}
		}
	}

	totalFrames := maxInt(fps, int(math.Ceil((float64(tl.TotalDurationMs)/1000.0)*float64(fps))))
	absAudio, _ := filepath.Abs(tl.MasterAudioPath)
	impactEnv := extractAudioImpactEnvelope(ctx, absAudio, fps, totalFrames)
	absOutMP4, _ := filepath.Abs(outMP4Path)
	tmpOutMP4 := absOutMP4 + ".part.mp4"
	_ = os.Remove(tmpOutMP4)

	ffArgs := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "rawvideo",
		"-pix_fmt", "rgb24",
		"-s", fmt.Sprintf("%dx%d", outW, outH),
		"-r", strconv.Itoa(fps),
		"-i", "pipe:0",
		"-i", absAudio,
	}
	if hasASS {
		ffArgs = append(ffArgs, "-vf", "ass=subtitles.ass")
	}
	// The frame producer owns the timeline. MP3 padding and accumulated
	// per-beat duration rounding can make the decoded mix shorter than it.
	// With -shortest FFmpeg can exit successfully while Go is still writing.
	duration := strconv.FormatFloat(float64(totalFrames)/float64(fps), 'f', 9, 64)
	ffArgs = append(ffArgs,
		"-map", "0:v:0", "-map", "1:a:0",
		"-af", "apad=whole_dur="+duration+",atrim=duration="+duration,
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "20",
		"-maxrate", "8500k",
		"-bufsize", "17000k",
		"-pix_fmt", "yuv420p",
		"-c:a", "aac",
		"-b:a", "192k",
		"-movflags", "+faststart",
		tmpOutMP4,
	)

	cmd := newHiddenCmd(ctx, ff, ffArgs...)
	cmd.Dir = workDir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 ffmpeg 失败：%w", err)
	}

	workers := minInt(8, maxInt(2, runtime.NumCPU()))
	batchSize := workers * 2
	frameBytes := outW * outH * 3
	batchBufs := make([][]byte, batchSize)
	scratchABufs := make([][]byte, batchSize)
	scratchBBufs := make([][]byte, batchSize)
	for i := range batchBufs {
		batchBufs[i] = make([]byte, frameBytes)
		scratchABufs[i] = make([]byte, frameBytes)
		scratchBBufs[i] = make([]byte, frameBytes)
	}

	var writeErr error
	written := 0
	fpsFloat := float64(fps)
	for baseFrame := 0; baseFrame < totalFrames; baseFrame += batchSize {
		if ctx.Err() != nil {
			writeErr = ctx.Err()
			break
		}
		count := minInt(batchSize, totalFrames-baseFrame)
		var wg sync.WaitGroup
		sem := make(chan struct{}, workers)
		for offset := 0; offset < count; offset++ {
			sem <- struct{}{}
			wg.Add(1)
			go func(off int) {
				defer wg.Done()
				defer func() { <-sem }()
				fIdx := baseFrame + off
				tMsFloat := (float64(fIdx) * 1000.0) / fpsFloat
				var imp float32
				if fIdx >= 0 && fIdx < len(impactEnv) {
					imp = impactEnv[fIdx]
				}
				renderSingleFrameRGB24(
					batchBufs[off], scratchABufs[off], scratchBBufs[off],
					outW, outH, prepared, seamGapPx,
					cfg.PresentationMode, hasSubtitles,
					tMsFloat, imp, tl.TotalDurationMs,
				)
			}(offset)
		}
		wg.Wait()

		for offset := 0; offset < count; offset++ {
			if _, wErr := stdin.Write(batchBufs[offset]); wErr != nil {
				writeErr = wErr
				break
			}
			written++
		}
		if writeErr != nil {
			break
		}
		if onProgress != nil {
			pct := 20 + int((float64(baseFrame+count)/float64(totalFrames))*74.0)
			onProgress(minInt(95, pct), fmt.Sprintf("正在渲染视频帧 (%d/%d)…", baseFrame+count, totalFrames))
		}
	}

	_ = stdin.Close()
	waitErr := cmd.Wait()
	if err := videoEncodeError(ctx, writeErr, waitErr, stderrBuf.String(), written, totalFrames); err != nil {
		_ = os.Remove(tmpOutMP4)
		return err
	}

	_ = os.Remove(absOutMP4)
	if err := os.Rename(tmpOutMP4, absOutMP4); err != nil {
		return err
	}
	if onProgress != nil {
		onProgress(100, "有声漫画 MP4 合成完成")
	}
	return nil
}

// Wait for FFmpeg before diagnosing a broken pipe. A reader that failed
// to open an audio file, for example, also closes its video input.
func videoEncodeError(ctx context.Context, writeErr, waitErr error, stderr string, written, total int) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if writeErr == nil && waitErr == nil {
		return nil
	}
	if detail := strings.TrimSpace(stderr); detail != "" {
		return fmt.Errorf("视频合成失败（已写入 %d/%d 帧），FFmpeg 提示：%s", written, total, firstNRunes(detail, 360))
	}
	if waitErr != nil {
		return fmt.Errorf("视频编码器异常退出（已写入 %d/%d 帧），请检查系统可用内存和磁盘空间后重试。%w", written, total, waitErr)
	}
	return fmt.Errorf("视频编码器提前结束（已写入 %d/%d 帧），请检查音轨和分镜时长后重试", written, total)
}
