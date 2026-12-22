package server

import (
	"crypto/sha256"
	"fmt"
	"github.com/yang0/handraw-client/internal/appdir"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

const sheetRule = "【定妆底色硬性要求】所有视角共用整幅均匀纯白纯色背景（#FFFFFF）。禁止场景、建筑、风景、渐变、纸纹、装饰、分隔线、地面、地平线和投影。画风和世界观仅用于角色本身，忽略参考图背景。"

func whiteSheet(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, sheetRule, "")) + "\n" + sheetRule
}
func isCastingSheet(layout, theme string) bool {
	return strings.EqualFold(strings.TrimSpace(layout), "IP-002") || strings.Contains(theme, "单人角色设定四视图") || strings.Contains(theme, "单人角色设定三视图") || strings.Contains(theme, sheetRule)
}

// Only trust full-height, separated silhouettes on a near-white turnaround.
// The first view is frontal by convention. Ambiguous compositions keep the original.
func sheetHeadBounds(im image.Image) (image.Rectangle, bool) {
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	if w*10 < h*14 || w > h*2 || h < 400 {
		return image.Rectangle{}, false
	}
	// The bottom label on a four-view sheet is not a fifth silhouette.
	// Ignore the footer only if a white row separates it from the figures.
	endY := b.Max.Y
	for y := b.Max.Y - h/14; y < b.Max.Y-h/18; y++ {
		blank := true
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := im.At(x, y).RGBA()
			if a > 0xafff && min(r, g, bl) < 0xd800 {
				blank = false
				break
			}
		}
		if blank {
			endY = y
			break
		}
	}
	var spans []image.Rectangle
	for x := b.Min.X; x < b.Max.X; x++ {
		top, bottom, count := b.Max.Y, b.Min.Y, 0
		for y := b.Min.Y; y < endY; y++ {
			r, g, bl, a := im.At(x, y).RGBA()
			if a > 0xafff && min(r, g, bl) < 0xd800 {
				top = min(y, top)
				bottom = y
				count++
			}
		}
		if count < h/60 {
			continue
		}
		col := image.Rect(x, top, x+1, bottom+1)
		if n := len(spans); n > 0 && x-spans[n-1].Max.X < w/50 {
			spans[n-1] = spans[n-1].Union(col)
		} else {
			spans = append(spans, col)
		}
	}
	if len(spans) != 3 && len(spans) != 4 {
		return image.Rectangle{}, false
	}
	for i, p := range spans {
		center := p.Min.X + p.Dx()/2
		expected := b.Min.X + (2*i+1)*w/(2*len(spans))
		if p.Dy() < h*7/10 || p.Dx() < w/15 || p.Dx() > w/3 || center < expected-w/12 || center > expected+w/12 || p.Min.Y <= b.Min.Y || p.Max.Y >= b.Max.Y {
			return image.Rectangle{}, false
		}
	}
	p := spans[0]
	size := p.Dy() / 4
	x := p.Min.X + (p.Dx()-size)/2
	y := max(b.Min.Y, p.Min.Y-size/12)
	rect := image.Rect(x, y, x+size, y+size)
	return rect, rect.In(b)
}

func (s *Server) sheetHeadReference(path string) string {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	root, _, clean, hidden := s.matchAllowedRevealPath(real)
	if root == "" || hidden {
		return path
	}
	f, err := os.Open(clean)
	if err != nil {
		return path
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width > 5000 || cfg.Height > 3000 || cfg.Width <= cfg.Height {
		return path
	}
	if _, err = f.Seek(0, 0); err != nil {
		return path
	}
	im, _, err := image.Decode(f)
	if err != nil {
		return path
	}
	rect, ok := sheetHeadBounds(im)
	if !ok {
		return path
	}
	head := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(head, head.Bounds(), im, rect.Min, draw.Src)
	dir := filepath.Join(appdir.Cache(), "casting-heads")
	if os.MkdirAll(dir, 0700) != nil {
		return path
	}
	dst := filepath.Join(dir, fmt.Sprintf("%x.png", sha256.Sum256(head.Pix)))
	if _, err = os.Stat(dst); err == nil {
		return dst
	}
	tmp, err := os.CreateTemp(dir, "head-*")
	if err != nil {
		return path
	}
	defer os.Remove(tmp.Name())
	err = png.Encode(tmp, head)
	if tmp.Close() != nil || err != nil || os.Rename(tmp.Name(), dst) != nil {
		return path
	}
	return dst
}
