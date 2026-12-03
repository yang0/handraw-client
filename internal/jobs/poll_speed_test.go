package jobs

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"
)

func TestSitePollDelayAdaptiveProgression(t *testing.T) {
	want := []time.Duration{
		1000 * time.Millisecond,
		1250 * time.Millisecond,
		1500 * time.Millisecond,
		2000 * time.Millisecond,
		2000 * time.Millisecond,
		2000 * time.Millisecond,
		2500 * time.Millisecond,
		2500 * time.Millisecond,
	}
	for i, exp := range want {
		if got := sitePollDelay(i); got != exp {
			t.Fatalf("sitePollDelay(%d) = %v, want %v", i, got, exp)
		}
	}
}

func TestMakeThumbBiLinearProducesValidJPEG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1200, 900))
	for y := 0; y < 900; y += 10 {
		for x := 0; x < 1200; x += 10 {
			img.Set(x, y, color.RGBA{R: 180, G: 80, B: 60, A: 255})
		}
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	thumbBytes, err := makeThumb(raw.Bytes(), 480)
	if err != nil {
		t.Fatalf("makeThumb failed: %v", err)
	}
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(thumbBytes))
	if err != nil {
		t.Fatalf("decode thumb failed: %v", err)
	}
	if fmtName != "jpeg" || cfg.Width != 480 || cfg.Height != 360 {
		t.Fatalf("unexpected thumb %s %dx%d", fmtName, cfg.Width, cfg.Height)
	}
}
