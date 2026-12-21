package jobs

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func makeTexturedRGBA(w, h int, seed int64, alpha uint8) *image.RGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*255/max(1, w) + rng.Intn(40)) % 256),
				G: uint8((y*255/max(1, h) + rng.Intn(40)) % 256),
				B: uint8((x + y + rng.Intn(60)) % 256),
				A: alpha,
			})
		}
	}
	return img
}

func TestPrepareSiteRefBytesCompressesLargeOpaquePNGToJPEG(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "large.png")
	src := makeTexturedRGBA(2200, 1600, 42, 255)
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	out, mime, passthrough, err := prepareSiteRefBytes(path)
	if err != nil {
		t.Fatalf("prepareSiteRefBytes error: %v", err)
	}
	if passthrough != "" {
		t.Fatalf("expected encoded bytes, got passthrough %q", passthrough)
	}
	if mime != "image/jpeg" {
		t.Fatalf("expected image/jpeg (never webp), got %q", mime)
	}
	if len(out) >= buf.Len() {
		t.Fatalf("expected compressed output < %d, got %d", buf.Len(), len(out))
	}
	if len(out) > siteRefTargetBytes {
		t.Fatalf("expected compressed output <= %d, got %d", siteRefTargetBytes, len(out))
	}
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode compressed output: %v", err)
	}
	if fmtName != "jpeg" {
		t.Fatalf("expected jpeg format, got %q", fmtName)
	}
	if cfg.Width > siteRefMaxEdge || cfg.Height > siteRefMaxEdge {
		t.Fatalf("expected longest edge <= %d, got %dx%d", siteRefMaxEdge, cfg.Width, cfg.Height)
	}
}

func TestPrepareSiteRefBytesKeepsSmallJPEGAndPNGUntouched(t *testing.T) {
	dir := t.TempDir()

	// Small JPEG
	jpath := filepath.Join(dir, "small.jpg")
	jsrc := makeTexturedRGBA(800, 600, 7, 255)
	var jbuf bytes.Buffer
	if err := jpeg.Encode(&jbuf, jsrc, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, jbuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	jout, jmime, _, err := prepareSiteRefBytes(jpath)
	if err != nil {
		t.Fatal(err)
	}
	if jmime != "image/jpeg" || !bytes.Equal(jout, jbuf.Bytes()) {
		t.Fatalf("expected small JPEG to pass through untouched (mime=%q, len=%d vs %d)", jmime, len(jout), jbuf.Len())
	}

	// Small transparent PNG
	ppath := filepath.Join(dir, "small_alpha.png")
	psrc := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for y := 40; y < 160; y++ {
		for x := 40; x < 160; x++ {
			psrc.SetRGBA(x, y, color.RGBA{R: 200, G: 60, B: 40, A: 255})
		}
	}
	var pbuf bytes.Buffer
	if err := png.Encode(&pbuf, psrc); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ppath, pbuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	pout, pmime, _, err := prepareSiteRefBytes(ppath)
	if err != nil {
		t.Fatal(err)
	}
	if pmime != "image/png" || !bytes.Equal(pout, pbuf.Bytes()) {
		t.Fatalf("expected small transparent PNG to pass through untouched (mime=%q)", pmime)
	}
}

func TestPrepareSiteRefBytesLargeTransparentPNGFlattensToWhiteNotBlack(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "large_alpha.png")
	// Transparent border + high-entropy noisy center so PNG stays well above siteRefPNGCapBytes.
	rng := rand.New(rand.NewSource(99))
	src := image.NewRGBA(image.Rect(0, 0, 1400, 1400))
	for y := 200; y < 1200; y++ {
		for x := 200; x < 1200; x++ {
			src.SetRGBA(x, y, color.RGBA{
				R: uint8(rng.Intn(256)),
				G: uint8(rng.Intn(256)),
				B: uint8(rng.Intn(256)),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	if buf.Len() <= siteRefPNGCapBytes {
		t.Fatalf("fixture too small: %d bytes", buf.Len())
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	out, mime, _, err := prepareSiteRefBytes(path)
	if err != nil {
		t.Fatal(err)
	}
	if mime != "image/jpeg" {
		t.Fatalf("expected fallback to image/jpeg, got %q", mime)
	}
	decoded, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := decoded.At(5, 5).RGBA()
	if r < 0xf000 || g < 0xf000 || b < 0xf000 {
		t.Fatalf("expected transparent corner flattened to white, got RGB=(%x,%x,%x)", r, g, b)
	}
}

func TestPrepareSiteRefBytesPreservesGIF(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "anim.gif")
	pal := color.Palette{color.White, color.Black}
	frame := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{
		Image: []*image.Paletted{frame, frame},
		Delay: []int{10, 10},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	out, mime, _, err := prepareSiteRefBytes(path)
	if err != nil {
		t.Fatal(err)
	}
	if mime != "image/gif" || !bytes.Equal(out, buf.Bytes()) {
		t.Fatalf("expected GIF to pass through untouched (mime=%q)", mime)
	}
}
