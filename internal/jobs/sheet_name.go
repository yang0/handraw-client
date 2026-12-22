package jobs

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"sync"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Share parsed fonts, never faces (each face has mutable glyph buffers).
var sheetFonts = sync.OnceValue(func() []func() *opentype.Font {
	win := os.Getenv("WINDIR")
	paths := []string{
		"/System/Library/Fonts/PingFang.ttc",
		"/System/Library/Fonts/STHeiti Medium.ttc",
		"/System/Library/Fonts/Supplemental/Songti.ttc",
		"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
	}
	if win != "" {
		for _, file := range []string{"msyhbd.ttc", "msyh.ttc", "simhei.ttf", "simsun.ttc", "simsunb.ttf", "seguisym.ttf", "arial.ttf"} {
			paths = append(paths, filepath.Join(win, "Fonts", file))
		}
	}
	var fonts []func() *opentype.Font
	for _, path := range paths {
		fonts = append(fonts, sync.OnceValue(func() *opentype.Font {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			collection, err := opentype.ParseCollection(data)
			if err != nil {
				return nil
			}
			f, _ := collection.Font(0)
			return f
		}))
	}
	return fonts
})

func sheetFont(name string) *opentype.Font {
next:
	for _, load := range sheetFonts() {
		f := load()
		if f == nil {
			continue
		}
		for _, r := range name {
			idx, err := f.GlyphIndex(nil, r)
			if err != nil || idx == 0 {
				continue next
			}
		}
		return f
	}
	return nil
}

// CanLabelSheet lets callers verify glyph coverage before spending a generation.
func CanLabelSheet(name string) bool { return name != "" && sheetFont(name) != nil }

func labelSheet(data []byte, name string) ([]byte, error) {
	if name == "" {
		return data, nil
	}
	f := sheetFont(name)
	if f == nil {
		return nil, fmt.Errorf("缺少支持角色名「%s」的字体", name)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 32 || h < 32 {
		return nil, fmt.Errorf("图片过小，无法标注角色名")
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	// Keep the original pixels when the requested bottom margin is clear.
	// Otherwise fit the entire sheet above the caption, without cropping feet.
	footer := max(8, h/14)
	clear := true
	for y := b.Max.Y - footer; y < b.Max.Y && clear; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := src.At(x, y).RGBA()
			if a > 0xafff && min(r, g, bl) < 0xeb00 {
				clear = false
				break
			}
		}
	}
	if clear {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	} else {
		offset := w * footer / (2 * h)
		xdraw.CatmullRom.Scale(dst, image.Rect(offset, 0, w-offset, h-footer), src, b, draw.Over, nil)
	}

	size := float64(footer) * 0.55
	for {
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			return nil, err
		}
		bounds, _ := font.BoundString(face, name)
		width := bounds.Max.X.Ceil() - bounds.Min.X.Floor()
		if width > w*9/10 && size > 1 {
			face.Close()
			size *= float64(w) * 0.88 / float64(width)
			continue
		}
		pen := font.Drawer{Dst: dst, Src: image.NewUniform(color.RGBA{42, 37, 33, 255}), Face: face,
			Dot: fixed.P(w/2, h-footer/2).Sub(bounds.Min.Add(bounds.Max).Div(fixed.I(2)))}
		pen.DrawString(name)
		face.Close()
		break
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
