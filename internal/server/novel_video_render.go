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

type normRect struct {
	X0, Y0, X1, Y1 float64
}

func (r normRect) center() (float64, float64) {
	return (r.X0 + r.X1) * 0.5, (r.Y0 + r.Y1) * 0.5
}

func (r normRect) width() float64  { return math.Max(0.05, r.X1-r.X0) }
func (r normRect) height() float64 { return math.Max(0.05, r.Y1-r.Y0) }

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

// detectComicPanels inspects an SB-* comic storyboard image for horizontal & vertical
// panel gutters (uniform white/paper/ink divider bands) and falls back to layout-aware
// multi-panel priors when panels are diagonal or borderless.
func detectComicPanels(img *image.RGBA, layoutCode string) []normRect {
	code := strings.ToUpper(strings.TrimSpace(layoutCode))
	isSB := strings.HasPrefix(code, "SB-")
	if !isSB && img == nil {
		return nil
	}

	if img != nil && isSB {
		w := img.Bounds().Dx()
		h := img.Bounds().Dy()
		if w >= 240 && h >= 240 {
			hSplits := detectGutterSplits(img, true)
			if len(hSplits) >= 1 && len(hSplits) <= 4 {
				var rects []normRect
				boundsY := append([]float64{0.03}, hSplits...)
				boundsY = append(boundsY, 0.97)
				for row := 0; row < len(boundsY)-1; row++ {
					y0, y1 := boundsY[row], boundsY[row+1]
					if y1-y0 < 0.16 {
						continue
					}
					vSplits := detectVerticalSplitInBand(img, y0, y1)
					if len(vSplits) == 1 {
						vx := vSplits[0]
						if vx > 0.28 && vx < 0.72 {
							rects = append(rects,
								normRect{X0: 0.03, Y0: y0, X1: vx - 0.01, Y1: y1},
								normRect{X0: vx + 0.01, Y0: y0, X1: 0.97, Y1: y1},
							)
							continue
						}
					}
					rects = append(rects, normRect{X0: 0.04, Y0: y0, X1: 0.96, Y1: y1})
				}
				if len(rects) >= 2 && len(rects) <= 6 {
					return rects
				}
			}
		}
	}

	if !isSB {
		return nil
	}
	switch code {
	case "SB-001":
		return []normRect{
			{X0: 0.04, Y0: 0.04, X1: 0.96, Y1: 0.49},
			{X0: 0.04, Y0: 0.51, X1: 0.96, Y1: 0.96},
		}
	case "SB-002":
		return []normRect{
			{X0: 0.04, Y0: 0.04, X1: 0.49, Y1: 0.49},
			{X0: 0.51, Y0: 0.04, X1: 0.96, Y1: 0.49},
			{X0: 0.04, Y0: 0.51, X1: 0.49, Y1: 0.96},
			{X0: 0.51, Y0: 0.51, X1: 0.96, Y1: 0.96},
		}
	case "SB-003":
		return []normRect{
			{X0: 0.04, Y0: 0.03, X1: 0.96, Y1: 0.33},
			{X0: 0.04, Y0: 0.35, X1: 0.96, Y1: 0.65},
			{X0: 0.04, Y0: 0.67, X1: 0.96, Y1: 0.97},
		}
	default: // SB-004 and cinematic irregular storyboards
		return []normRect{
			{X0: 0.04, Y0: 0.04, X1: 0.96, Y1: 0.34},
			{X0: 0.04, Y0: 0.36, X1: 0.49, Y1: 0.68},
			{X0: 0.51, Y0: 0.36, X1: 0.96, Y1: 0.68},
			{X0: 0.04, Y0: 0.70, X1: 0.96, Y1: 0.96},
		}
	}
}

func detectGutterSplits(img *image.RGBA, horizontal bool) []float64 {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	primaryLen := h
	crossLen := w
	if !horizontal {
		primaryLen = w
		crossLen = h
	}
	startIdx := int(float64(primaryLen) * 0.20)
	endIdx := int(float64(primaryLen) * 0.80)

	var candidates []int
	step := maxInt(2, crossLen/64)
	for p := startIdx; p < endIdx; p++ {
		var sum, sumSq float64
		cnt := 0
		margin := int(float64(crossLen) * 0.08)
		for c := margin; c < crossLen-margin; c += step {
			var x, y int
			if horizontal {
				x, y = c, p
			} else {
				x, y = p, c
			}
			off := img.PixOffset(x, y)
			lum := 0.299*float64(img.Pix[off]) + 0.587*float64(img.Pix[off+1]) + 0.114*float64(img.Pix[off+2])
			sum += lum
			sumSq += lum * lum
			cnt++
		}
		if cnt < 4 {
			continue
		}
		mean := sum / float64(cnt)
		variance := sumSq/float64(cnt) - mean*mean
		// Comic panel borders/gutters are either very bright paper (>=232) or solid dark ink (<=28) with tiny variance.
		if variance < 38 && (mean >= 232 || mean <= 28) {
			candidates = append(candidates, p)
		}
	}

	// Cluster contiguous gutter lines and enforce minimum panel span (0.20).
	var splits []float64
	i := 0
	for i < len(candidates) {
		j := i
		for j+1 < len(candidates) && candidates[j+1]-candidates[j] <= 8 {
			j++
		}
		mid := float64(candidates[i]+candidates[j]) * 0.5 / float64(primaryLen)
		if len(splits) == 0 || mid-splits[len(splits)-1] >= 0.22 {
			splits = append(splits, mid)
		}
		i = j + 1
	}
	return splits
}

func detectVerticalSplitInBand(img *image.RGBA, y0Norm, y1Norm float64) []float64 {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	ya := maxInt(0, int(float64(h)*(y0Norm+0.04)))
	yb := minInt(h-1, int(float64(h)*(y1Norm-0.04)))
	if yb-ya < 32 {
		return nil
	}
	startX := int(float64(w) * 0.30)
	endX := int(float64(w) * 0.70)
	stepY := maxInt(2, (yb-ya)/36)

	var candidates []int
	for x := startX; x < endX; x++ {
		var sum, sumSq float64
		cnt := 0
		for y := ya; y <= yb; y += stepY {
			off := img.PixOffset(x, y)
			lum := 0.299*float64(img.Pix[off]) + 0.587*float64(img.Pix[off+1]) + 0.114*float64(img.Pix[off+2])
			sum += lum
			sumSq += lum * lum
			cnt++
		}
		if cnt < 4 {
			continue
		}
		mean := sum / float64(cnt)
		variance := sumSq/float64(cnt) - mean*mean
		if variance < 38 && (mean >= 232 || mean <= 28) {
			candidates = append(candidates, x)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	mid := float64(candidates[0]+candidates[len(candidates)-1]) * 0.5 / float64(w)
	return []float64{mid}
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

// buildShotCameraChoreography constructs anti-template sub-pixel camera trajectories:
// - Multi-panel SB-* pages get Guided View panel-by-panel tracking + whip-pans;
// - Single-frame pages rotate through plot-driven cinematic grammar without back-to-back repeats.
func buildShotCameraChoreography(
	img *image.RGBA,
	layoutCode, role, visualKind, themeText string,
	shotIdx, totalShots int,
	prevPreset string,
) (preset string, panelCount int, impactFlash bool, keyframes []NovelCameraKeyframe) {
	panels := detectComicPanels(img, layoutCode)
	if len(panels) >= 2 {
		n := len(panels)
		var kfs []NovelCameraKeyframe
		// Dwell on each panel for 72% of its slice, then whip-pan smoothly to the next panel in 28%!
		sliceSpan := 0.88 / float64(n)
		for i, p := range panels {
			cx, cy := p.center()
			zoom := math.Min(2.05, math.Max(1.42, 0.86/math.Max(p.width(), p.height())))
			// Clamp center so zoomed viewport stays cleanly inside artwork [0..1]
			halfSpan := 0.5 / zoom
			cx = math.Max(halfSpan, math.Min(1.0-halfSpan, cx))
			cy = math.Max(halfSpan, math.Min(1.0-halfSpan, cy))

			tEnter := float64(i) * sliceSpan
			tHoldEnd := tEnter + sliceSpan*0.72
			driftX := 0.015
			if i%2 == 1 {
				driftX = -0.015
			}
			kfs = append(kfs,
				NovelCameraKeyframe{
					TNorm:  math.Round(tEnter*1000) / 1000,
					CX:     cx - driftX,
					CY:     cy,
					Zoom:   zoom * 0.98,
					Easing: "whipOut",
				},
				NovelCameraKeyframe{
					TNorm:  math.Round(tHoldEnd*1000) / 1000,
					CX:     math.Max(halfSpan, math.Min(1.0-halfSpan, cx+driftX)),
					CY:     cy,
					Zoom:   zoom * 1.03,
					Easing: "easeInOutCubic",
				},
			)
		}
		// Final 12%: pull out slightly to reveal page composition before cutting
		kfs = append(kfs, NovelCameraKeyframe{
			TNorm:  1.0,
			CX:     0.50,
			CY:     0.52,
			Zoom:   1.04,
			Easing: "whipOut",
		})
		return "guided_panels", n, false, kfs
	}

	// Single-frame plot-driven camera selection
	isCover := shotIdx == 0 || role == "cover" || visualKind == "cover"
	isLast := shotIdx == totalShots-1 || role == "cliffhanger" || visualKind == "cliffhanger"
	hasClimaxKw := strings.Contains(themeText, "骤缩") || strings.Contains(themeText, "破门") ||
		strings.Contains(themeText, "滴血") || strings.Contains(themeText, "反转") ||
		strings.Contains(themeText, "暴") || strings.Contains(themeText, "惊") || strings.Contains(themeText, "斩")

	switch {
	case isCover:
		preset = "crash_push"
	case isLast:
		preset = "cliffhanger_pull"
	case hasClimaxKw && prevPreset != "impact_hit":
		preset = "impact_hit"
	case visualKind == "world_map" || visualKind == "clue_infographic":
		preset = "parallax_drift"
	default:
		cycle := []string{"whip_dialogue", "parallax_drift", "impact_hit", "focus_rise"}
		preset = cycle[shotIdx%len(cycle)]
		if preset == prevPreset {
			preset = cycle[(shotIdx+1)%len(cycle)]
		}
	}

	switch preset {
	case "crash_push":
		// Fast dramatic push-in during first 35%, then slow suspenseful creep
		return preset, 1, true, []NovelCameraKeyframe{
			{TNorm: 0.0, CX: 0.50, CY: 0.48, Zoom: 1.02, Easing: "whipOut"},
			{TNorm: 0.32, CX: 0.50, CY: 0.44, Zoom: 1.24, Easing: "whipOut"},
			{TNorm: 1.0, CX: 0.50, CY: 0.42, Zoom: 1.31, Easing: "easeInOutCubic"},
		}
	case "whip_dialogue":
		return preset, 1, false, []NovelCameraKeyframe{
			{TNorm: 0.0, CX: 0.39, CY: 0.44, Zoom: 1.28, Easing: "easeInOutCubic"},
			{TNorm: 0.45, CX: 0.42, CY: 0.44, Zoom: 1.31, Easing: "easeInOutCubic"},
			{TNorm: 0.62, CX: 0.61, CY: 0.47, Zoom: 1.30, Easing: "whipOut"},
			{TNorm: 1.0, CX: 0.58, CY: 0.46, Zoom: 1.24, Easing: "easeInOutCubic"},
		}
	case "impact_hit":
		return preset, 1, true, []NovelCameraKeyframe{
			{TNorm: 0.0, CX: 0.50, CY: 0.50, Zoom: 1.05, TiltDeg: 0, Easing: "snapImpact"},
			{TNorm: 0.18, CX: 0.50, CY: 0.43, Zoom: 1.34, TiltDeg: -1.1, Easing: "snapImpact"},
			{TNorm: 1.0, CX: 0.50, CY: 0.45, Zoom: 1.26, TiltDeg: 0, Easing: "easeInOutCubic"},
		}
	case "cliffhanger_pull":
		return preset, 1, false, []NovelCameraKeyframe{
			{TNorm: 0.0, CX: 0.50, CY: 0.43, Zoom: 1.32, Easing: "easeInOutCubic"},
			{TNorm: 0.75, CX: 0.50, CY: 0.49, Zoom: 1.06, Easing: "easeInOutCubic"},
			{TNorm: 1.0, CX: 0.50, CY: 0.50, Zoom: 1.01, Easing: "easeInOutCubic"},
		}
	case "focus_rise":
		return preset, 1, false, []NovelCameraKeyframe{
			{TNorm: 0.0, CX: 0.50, CY: 0.62, Zoom: 1.28, Easing: "easeInOutCubic"},
			{TNorm: 1.0, CX: 0.50, CY: 0.38, Zoom: 1.22, Easing: "easeInOutCubic"},
		}
	default: // parallax_drift
		return "parallax_drift", 1, false, []NovelCameraKeyframe{
			{TNorm: 0.0, CX: 0.42, CY: 0.53, Zoom: 1.18, Easing: "easeInOutCubic"},
			{TNorm: 1.0, CX: 0.58, CY: 0.46, Zoom: 1.23, Easing: "easeInOutCubic"},
		}
	}
}

func applyCameraEase(u float64, mode string) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	switch mode {
	case "whipOut":
		// Expo/Quint fast launch, silky settle
		inv := 1.0 - u
		return 1.0 - inv*inv*inv*inv
	case "snapImpact":
		inv := 1.0 - u
		return 1.0 - inv*inv*inv*inv*inv
	case "linear":
		return u
	default: // easeInOutCubic
		if u < 0.5 {
			return 4 * u * u * u
		}
		p := -2*u + 2
		return 1.0 - (p*p*p)/2.0
	}
}

func evalCameraAt(kfs []NovelCameraKeyframe, tNorm float64) (cx, cy, zoom, tilt float64) {
	if len(kfs) == 0 {
		return 0.5, 0.5, 1.08, 0
	}
	if tNorm <= kfs[0].TNorm || len(kfs) == 1 {
		k := kfs[0]
		return k.CX, k.CY, math.Max(1.0, k.Zoom), k.TiltDeg
	}
	last := kfs[len(kfs)-1]
	if tNorm >= last.TNorm {
		return last.CX, last.CY, math.Max(1.0, last.Zoom), last.TiltDeg
	}
	for i := 0; i < len(kfs)-1; i++ {
		a := kfs[i]
		b := kfs[i+1]
		if tNorm >= a.TNorm && tNorm <= b.TNorm {
			span := b.TNorm - a.TNorm
			u := 0.0
			if span > 1e-6 {
				u = (tNorm - a.TNorm) / span
			}
			e := applyCameraEase(u, b.Easing)
			cx = a.CX + (b.CX-a.CX)*e
			cy = a.CY + (b.CY-a.CY)*e
			zoom = math.Max(1.0, a.Zoom+(b.Zoom-a.Zoom)*e)
			tilt = a.TiltDeg + (b.TiltDeg-a.TiltDeg)*e
			return
		}
	}
	return last.CX, last.CY, math.Max(1.0, last.Zoom), last.TiltDeg
}

// buildMoodBackdropRGB pre-computes a blurred, darkened 1080x1920 atmospheric stage
// derived from the slide artwork's own color palette so 3:4 hand-drawn frames sit seamlessly
// inside a 9:16 vertical cinema frame with a safe lower subtitle zone.
func buildMoodBackdropRGB(src *image.RGBA, outW, outH int) []byte {
	// Downsample to tiny 36x64 grid, box-blur 2 passes, then bilinear-upsample + darken + vignette!
	gw, gh := 36, 64
	grid := make([][3]float64, gw*gh)
	sw := src.Bounds().Dx()
	sh := src.Bounds().Dy()

	for gy := 0; gy < gh; gy++ {
		sy := minInt(sh-1, (gy*sh)/gh)
		for gx := 0; gx < gw; gx++ {
			sx := minInt(sw-1, (gx*sw)/gw)
			off := src.PixOffset(sx, sy)
			// Darken to 24% luminance with deep warm-ink undertone so foreground artwork pops!
			r := float64(src.Pix[off])*0.22 + 12
			g := float64(src.Pix[off+1])*0.21 + 11
			b := float64(src.Pix[off+2])*0.23 + 14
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
		fy := (float64(y) / float64(outH-1)) * float64(gh-1)
		y0 := int(fy)
		y1 := minInt(gh-1, y0+1)
		wy := fy - float64(y0)
		nyNorm := (float64(y)/float64(outH) - 0.46) * 2.0
		// Extra bottom gradient darkening in subtitle safe zone (y > 76%)
		subShade := 1.0
		if y > int(float64(outH)*0.75) {
			u := float64(y-int(float64(outH)*0.75)) / float64(outH-int(float64(outH)*0.75))
			subShade = 1.0 - 0.48*u
		}
		for x := 0; x < outW; x++ {
			fx := (float64(x) / float64(outW-1)) * float64(gw-1)
			x0 := int(fx)
			x1 := minInt(gw-1, x0+1)
			wx := fx - float64(x0)

			c00 := grid[y0*gw+x0]
			c10 := grid[y0*gw+x1]
			c01 := grid[y1*gw+x0]
			c11 := grid[y1*gw+x1]

			nxNorm := (float64(x)/float64(outW) - 0.5) * 2.0
			vig := math.Max(0.42, 1.0-0.26*(nxNorm*nxNorm+nyNorm*nyNorm)) * subShade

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

type preparedVideoShot struct {
	shot     NovelVideoShot
	src      *image.RGBA
	backdrop []byte
}

// renderSingleFrameRGB24 renders one 1080x1920 RGB24 frame at exact timestamp tMs
// with sub-pixel bilinear camera sampling, cross-shot whip transition, impact shake/flash,
// and living hand-drawn atmosphere particles.
func renderSingleFrameRGB24(
	dst []byte,
	outW, outH int,
	shots []preparedVideoShot,
	tMs int,
	totalDurMs int,
) {
	if len(shots) == 0 {
		return
	}
	activeIdx := len(shots) - 1
	for i, ps := range shots {
		if tMs < ps.shot.EndMs || i == len(shots)-1 {
			activeIdx = i
			break
		}
	}
	cur := shots[activeIdx]
	localMs := maxInt(0, tMs-cur.shot.StartMs)
	durMs := maxInt(1, cur.shot.DurationMs)
	tNorm := math.Min(1.0, float64(localMs)/float64(durMs))

	copy(dst, cur.backdrop)

	cx, cy, zoom, _ := evalCameraAt(cur.shot.CameraKeyframes, tNorm)

	// Damped impact micro-shake at shot start for climax / crash_push shots
	var shakeX, shakeY float64
	if cur.shot.ImpactFlash && localMs < 320 {
		u := float64(localMs) / 320.0
		amp := (1.0 - u) * (1.0 - u) * 14.0
		shakeX = math.Sin(float64(localMs)*0.11) * amp
		shakeY = math.Cos(float64(localMs)*0.15) * amp * 0.7
	} else {
		// Subtle organic handheld breathing (eliminates frozen digital look)
		tSec := float64(tMs) / 1000.0
		shakeX = math.Sin(tSec*1.35+float64(activeIdx)) * 2.2
		shakeY = math.Cos(tSec*1.05+float64(activeIdx)*1.7) * 1.8
	}

	srcW := float64(cur.src.Bounds().Dx())
	srcH := float64(cur.src.Bounds().Dy())
	srcAspect := srcW / math.Max(1, srcH)

	// Stage card layout:
	// - Tall 9:16 images (~0.56) fill almost the full stage (top-aligned above subtitle bar);
	// - 3:4 / 1:1 / 4:3 hand-drawn cards sit cleanly in the upper cinema stage (y=136..1480)
	//   leaving y=1500..1860 completely open for non-occluding safe-zone subtitles!
	var stageX0, stageY0, stageW, stageH int
	if srcAspect < 0.64 {
		stageW = outW
		stageH = outH
		stageX0 = 0
		stageY0 = 0
	} else {
		stageW = outW - 64 // 1016px wide on 1080 canvas
		stageH = int(math.Round(float64(stageW) / math.Max(0.72, math.Min(1.35, srcAspect))))
		maxStageH := int(float64(outH) * 0.71) // <= 1363px so bottom 550px is clear for subtitles
		if stageH > maxStageH {
			stageH = maxStageH
			stageW = int(math.Round(float64(stageH) * srcAspect))
		}
		stageX0 = (outW - stageW) / 2
		stageY0 = maxInt(118, (int(float64(outH)*0.78)-stageH)/2+36)
	}

	stageX0 = minInt(outW-16, maxInt(0, stageX0+int(math.Round(shakeX))))
	stageY0 = minInt(outH-16, maxInt(0, stageY0+int(math.Round(shakeY))))
	if stageX0+stageW > outW {
		stageW = outW - stageX0
	}
	if stageY0+stageH > outH {
		stageH = outH - stageY0
	}

	// Draw subtle warm-paper/ink frame border around non-fullscreen stage card
	if stageW < outW {
		drawCardFrameBorder(dst, outW, outH, stageX0, stageY0, stageW, stageH)
	}

	// Compute visible crop window in source image coordinates with aspect-ratio preservation
	stageAspect := float64(stageW) / math.Max(1, float64(stageH))
	var winW, winH float64
	if srcAspect > stageAspect {
		winH = srcH / zoom
		winW = winH * stageAspect
	} else {
		winW = srcW / zoom
		winH = winW / stageAspect
	}
	winX0 := cx*srcW - winW*0.5
	winY0 := cy*srcH - winH*0.5
	winX0 = math.Max(0, math.Min(srcW-winW, winX0))
	winY0 = math.Max(0, math.Min(srcH-winH, winY0))

	// Fast sub-pixel bilinear sampling of source RGBA into dst RGB24!
	pix := cur.src.Pix
	stride := cur.src.Stride
	maxSX := cur.src.Bounds().Dx() - 1
	maxSY := cur.src.Bounds().Dy() - 1
	invStageW := winW / math.Max(1, float64(stageW-1))
	invStageH := winH / math.Max(1, float64(stageH-1))

	for dy := 0; dy < stageH; dy++ {
		sy := winY0 + float64(dy)*invStageH
		y0 := int(sy)
		if y0 < 0 {
			y0 = 0
		} else if y0 > maxSY {
			y0 = maxSY
		}
		y1 := y0 + 1
		if y1 > maxSY {
			y1 = maxSY
		}
		wy := uint32((sy - float64(y0)) * 256.0)
		wyInv := 256 - wy
		row0 := y0 * stride
		row1 := y1 * stride
		dstRow := ((stageY0+dy)*outW + stageX0) * 3

		for dx := 0; dx < stageW; dx++ {
			sx := winX0 + float64(dx)*invStageW
			x0 := int(sx)
			if x0 < 0 {
				x0 = 0
			} else if x0 > maxSX {
				x0 = maxSX
			}
			x1 := x0 + 1
			if x1 > maxSX {
				x1 = maxSX
			}
			wx := uint32((sx - float64(x0)) * 256.0)
			wxInv := 256 - wx

			w00 := wxInv * wyInv
			w10 := wx * wyInv
			w01 := wxInv * wy
			w11 := wx * wy

			o00 := row0 + x0*4
			o10 := row0 + x1*4
			o01 := row1 + x0*4
			o11 := row1 + x1*4

			di := dstRow + dx*3
			dst[di] = uint8((uint32(pix[o00])*w00 + uint32(pix[o10])*w10 + uint32(pix[o01])*w01 + uint32(pix[o11])*w11) >> 16)
			dst[di+1] = uint8((uint32(pix[o00+1])*w00 + uint32(pix[o10+1])*w10 + uint32(pix[o01+1])*w01 + uint32(pix[o11+1])*w11) >> 16)
			dst[di+2] = uint8((uint32(pix[o00+2])*w00 + uint32(pix[o10+2])*w10 + uint32(pix[o01+2])*w01 + uint32(pix[o11+2])*w11) >> 16)
		}
	}

	// Living hand-drawn atmosphere overlay (snow / rain / embers / candle / dust)
	renderLivingAtmosphereOverlay(dst, outW, outH, stageX0, stageY0, stageW, stageH, cur.shot.Atmosphere, tMs, activeIdx)

	// Crisp 150ms cross-shot transition fade/flash at shot boundary + cliffhanger dim-out
	if activeIdx > 0 && localMs < 140 {
		alpha := (1.0 - float64(localMs)/140.0) * 0.32
		tintCrossTransition(dst, alpha, color.RGBA{R: 14, G: 14, B: 18})
	}
	if cur.shot.ImpactFlash && localMs < 110 {
		flash := (1.0 - float64(localMs)/110.0) * 0.46
		tintCrossTransition(dst, flash, color.RGBA{R: 252, G: 247, B: 238})
	}
	if activeIdx == len(shots)-1 && totalDurMs > 1200 && tMs > totalDurMs-900 {
		u := float64(tMs-(totalDurMs-900)) / 900.0
		tintCrossTransition(dst, u*u*0.62, color.RGBA{R: 8, G: 8, B: 12})
	}
}

func drawCardFrameBorder(dst []byte, outW, outH, x0, y0, w, h int) {
	pad := 4
	bx0 := maxInt(0, x0-pad)
	by0 := maxInt(0, y0-pad)
	bx1 := minInt(outW-1, x0+w+pad)
	by1 := minInt(outH-1, y0+h+pad)
	// Warm subtle antique-paper border frame (rgba(235, 224, 208, 0.38))
	for y := by0; y < by1; y++ {
		if y >= y0 && y < y0+h {
			for _, xr := range [][2]int{{bx0, x0}, {x0 + w, bx1}} {
				for x := xr[0]; x < xr[1]; x++ {
					i := (y*outW + x) * 3
					dst[i] = uint8((uint32(dst[i])*158 + 232*98) >> 8)
					dst[i+1] = uint8((uint32(dst[i+1])*158 + 220*98) >> 8)
					dst[i+2] = uint8((uint32(dst[i+2])*158 + 202*98) >> 8)
				}
			}
		} else {
			for x := bx0; x < bx1; x++ {
				i := (y*outW + x) * 3
				dst[i] = uint8((uint32(dst[i])*158 + 232*98) >> 8)
				dst[i+1] = uint8((uint32(dst[i+1])*158 + 220*98) >> 8)
				dst[i+2] = uint8((uint32(dst[i+2])*158 + 202*98) >> 8)
			}
		}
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

func renderLivingAtmosphereOverlay(dst []byte, outW, outH, sx0, sy0, sw, sh int, mode string, tMs int, seed int) {
	if mode == "" || mode == "none" {
		return
	}
	t := float64(tMs) / 1000.0
	hash := func(i int) float64 {
		h := uint32(i*747796405 + seed*2891336453 + 1013904223)
		h = ((h >> ((h >> 28) + 4)) ^ h) * 277803737
		h = (h >> 22) ^ h
		return float64(h&0xFFFF) / 65535.0
	}

	switch mode {
	case "snow":
		for i := 0; i < 54; i++ {
			speedY := 95.0 + hash(i*3+1)*135.0
			driftAmp := 18.0 + hash(i*3+2)*26.0
			rad := 2.2 + hash(i*5)*3.8
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)+math.Sin(t*1.3+float64(i))*driftAmp+float64(sw), float64(sw))
			py := float64(sy0) + math.Mod(hash(i*7)*float64(sh)+t*speedY, float64(sh))
			blendDisc(dst, outW, outH, px, py, rad, 248, 250, 255, 0.52)
		}
	case "rain":
		for i := 0; i < 68; i++ {
			speedY := 680.0 + hash(i*3)*380.0
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)-t*120.0+float64(sw)*10, float64(sw))
			py := float64(sy0) + math.Mod(hash(i*5)*float64(sh)+t*speedY, float64(sh))
			length := int(22 + hash(i*9)*24)
			for s := 0; s < length; s++ {
				rx := int(px) - s/4
				ry := int(py) + s
				if rx < sx0 || rx >= sx0+sw || ry < sy0 || ry >= sy0+sh {
					continue
				}
				idx := (ry*outW + rx) * 3
				dst[idx] = uint8((uint32(dst[idx])*205 + 210*51) >> 8)
				dst[idx+1] = uint8((uint32(dst[idx+1])*205 + 225*51) >> 8)
				dst[idx+2] = uint8((uint32(dst[idx+2])*205 + 245*51) >> 8)
			}
		}
	case "embers":
		for i := 0; i < 42; i++ {
			speedY := 75.0 + hash(i*3)*115.0
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)+math.Sin(t*2.1+float64(i))*24.0+float64(sw), float64(sw))
			py := float64(sy0+sh) - math.Mod(hash(i*11)*float64(sh)+t*speedY, float64(sh))
			rad := 2.0 + hash(i*13)*3.4
			flicker := 0.38 + 0.34*math.Sin(t*6.5+float64(i))
			blendDisc(dst, outW, outH, px, py, rad, 255, uint8(135+hash(i*2)*85), 48, flicker)
		}
	case "candle":
		// Subtle warm flickering candlelight glow + drifting warm dust motes
		flick := 0.05 + 0.03*math.Sin(t*5.2) + 0.015*math.Sin(t*11.7)
		blendDisc(dst, outW, outH, float64(sx0+sw/2), float64(sy0+sh/2), float64(sw)*0.55, 255, 198, 128, flick)
		for i := 0; i < 24; i++ {
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)+math.Sin(t*0.8+float64(i))*22.0+float64(sw), float64(sw))
			py := float64(sy0+sh) - math.Mod(hash(i*5)*float64(sh)+t*28.0, float64(sh))
			blendDisc(dst, outW, outH, px, py, 2.4+hash(i*9)*2.2, 255, 226, 168, 0.34)
		}
	default: // dust
		for i := 0; i < 28; i++ {
			px := float64(sx0) + math.Mod(hash(i)*float64(sw)+t*(12.0+hash(i*3)*18.0), float64(sw))
			py := float64(sy0) + math.Mod(hash(i*7)*float64(sh)+math.Sin(t*0.9+float64(i))*20.0+float64(sh), float64(sh))
			blendDisc(dst, outW, outH, px, py, 2.0+hash(i*11)*2.5, 250, 242, 224, 0.30)
		}
	}
}

// renderMotionComicMP4 encodes a complete 1080x1920 H.264 + AAC .mp4 video and .srt file
// from a prepared NovelVideoTimeline, reporting live progress via onProgress(0..100, stage).
func renderMotionComicMP4(
	ctx context.Context,
	workDir string,
	outMP4Path string,
	outSRTPath string,
	tl *NovelVideoTimeline,
	onProgress func(pct int, stage string),
) error {
	ff, err := resolveExternalMediaTool("ffmpeg")
	if err != nil {
		return fmt.Errorf("未检测到本机 ffmpeg，无法压制 MP4 视频：%w", err)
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

	outW := tl.Config.Width
	outH := tl.Config.Height
	fps := tl.Config.FPS
	if outW <= 0 {
		outW = 1080
	}
	if outH <= 0 {
		outH = 1920
	}
	if fps <= 0 {
		fps = 30
	}

	if onProgress != nil {
		onProgress(12, "正在加载高清手绘分镜与构建景深舞台…")
	}

	prepared := make([]preparedVideoShot, 0, len(tl.Shots))
	for _, sh := range tl.Shots {
		rgba, lErr := loadSlideRGBA(sh.ImagePath)
		if lErr != nil {
			continue
		}
		prepared = append(prepared, preparedVideoShot{
			shot:     sh,
			src:      rgba,
			backdrop: buildMoodBackdropRGB(rgba, outW, outH),
		})
	}
	if len(prepared) == 0 {
		return fmt.Errorf("无法读取任何已完成的分镜图片文件")
	}

	// Write companion .srt and burn-in .ass inside workDir (relative filename avoids Windows drive colon issues in -vf ass=subtitles.ass!)
	srtContent := buildSRTContent(tl.Subtitles)
	if outSRTPath != "" && srtContent != "" {
		_ = os.WriteFile(outSRTPath, []byte(srtContent), 0o644)
	}
	assContent := buildASSContent(outW, outH, tl.OpeningHookText, tl.Subtitles, tl.Config.SubtitleStyle)
	hasASS := false
	if assContent != "" {
		assPath := filepath.Join(workDir, "subtitles.ass")
		if wErr := os.WriteFile(assPath, []byte(assContent), 0o644); wErr == nil {
			hasASS = true
		}
	}

	totalFrames := maxInt(fps, int(math.Ceil((float64(tl.TotalDurationMs)/1000.0)*float64(fps))))
	absAudio, _ := filepath.Abs(tl.MasterAudioPath)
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
	ffArgs = append(ffArgs,
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "20",
		"-pix_fmt", "yuv420p",
		"-c:a", "aac",
		"-b:a", "192k",
		"-shortest",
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
	cmd.Stderr = &writerFunc{fn: func(p []byte) (int, error) {
		stderrBuf.Write(p)
		return len(p), nil
	}}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 ffmpeg 失败：%w", err)
	}

	// Parallel batch frame rendering across CPU cores while preserving exact frame order!
	workers := minInt(8, maxInt(2, runtime.NumCPU()))
	batchSize := workers * 2
	frameBytes := outW * outH * 3
	batchBufs := make([][]byte, batchSize)
	for i := range batchBufs {
		batchBufs[i] = make([]byte, frameBytes)
	}

	var writeErr error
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
				tMs := (fIdx * 1000) / fps
				renderSingleFrameRGB24(batchBufs[off], outW, outH, prepared, tMs, tl.TotalDurationMs)
			}(offset)
		}
		wg.Wait()

		for offset := 0; offset < count; offset++ {
			if _, wErr := stdin.Write(batchBufs[offset]); wErr != nil {
				writeErr = wErr
				break
			}
		}
		if writeErr != nil {
			break
		}
		if onProgress != nil {
			pct := 20 + int((float64(baseFrame+count)/float64(totalFrames))*74.0)
			onProgress(minInt(95, pct), fmt.Sprintf("正在渲染动态漫分格运镜帧 (%d/%d)…", baseFrame+count, totalFrames))
		}
	}

	_ = stdin.Close()
	waitErr := cmd.Wait()
	if writeErr != nil {
		_ = os.Remove(tmpOutMP4)
		return fmt.Errorf("写入视频帧流中断：%w (%s)", writeErr, firstNRunes(stderrBuf.String(), 200))
	}
	if waitErr != nil {
		_ = os.Remove(tmpOutMP4)
		return fmt.Errorf("ffmpeg 编码 MP4 失败：%w (%s)", waitErr, firstNRunes(stderrBuf.String(), 240))
	}

	_ = os.Remove(absOutMP4)
	if err := os.Rename(tmpOutMP4, absOutMP4); err != nil {
		return err
	}
	if onProgress != nil {
		onProgress(100, "漫剧成片 MP4 压制完成！")
	}
	return nil
}

type writerFunc struct {
	fn func([]byte) (int, error)
}

func (wf *writerFunc) Write(p []byte) (int, error) { return wf.fn(p) }
