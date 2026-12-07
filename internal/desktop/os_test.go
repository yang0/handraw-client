package desktop

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// Minimal valid 1x1 lossless WebP (RIFF/WEBP/VP8L) decoded by golang.org/x/image/webp.
const tinyWebPBase64 = "UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA="

func TestPrepareClipboardImagePath(t *testing.T) {
	dir := t.TempDir()

	// 1. Create PNG fixture
	pngPath := filepath.Join(dir, "sample.png")
	im := image.NewRGBA(image.Rect(0, 0, 4, 4))
	im.Set(0, 0, color.RGBA{R: 200, G: 60, B: 40, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, im); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(pngPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	// 2. Create JPEG fixture
	jpgPath := filepath.Join(dir, "sample.jpg")
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, im, nil); err != nil {
		t.Fatalf("encode jpg: %v", err)
	}
	if err := os.WriteFile(jpgPath, jpgBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write jpg: %v", err)
	}

	// 3. Create WebP fixture (including a misnamed .png carrying WebP bytes)
	webpBytes, err := base64.StdEncoding.DecodeString(tinyWebPBase64)
	if err != nil {
		t.Fatalf("decode tiny webp fixture: %v", err)
	}
	webpPath := filepath.Join(dir, "sample.webp")
	if err := os.WriteFile(webpPath, webpBytes, 0o644); err != nil {
		t.Fatalf("write webp: %v", err)
	}

	// PNG passes through unchanged on both windows and darwin
	for _, goos := range []string{"windows", "darwin"} {
		got, cleanup, err := prepareClipboardImagePath(pngPath, goos)
		if err != nil {
			t.Fatalf("png on %s: %v", goos, err)
		}
		if got != pngPath {
			t.Fatalf("png on %s: expected passthrough %q, got %q", goos, pngPath, got)
		}
		cleanup()
	}

	// JPEG passes through on windows (GDI+ supports JPEG) but transcodes to PNG on darwin (PNGf)
	gotWinJpg, cleanupWinJpg, err := prepareClipboardImagePath(jpgPath, "windows")
	if err != nil {
		t.Fatalf("jpg on windows: %v", err)
	}
	if gotWinJpg != jpgPath {
		t.Fatalf("jpg on windows: expected passthrough, got %q", gotWinJpg)
	}
	cleanupWinJpg()

	gotMacJpg, cleanupMacJpg, err := prepareClipboardImagePath(jpgPath, "darwin")
	if err != nil {
		t.Fatalf("jpg on darwin: %v", err)
	}
	if gotMacJpg == jpgPath {
		t.Fatalf("jpg on darwin: expected temp PNG transcode")
	}
	b, err := os.ReadFile(gotMacJpg)
	if err != nil || !bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("jpg on darwin: transcoded file is not PNG (err=%v)", err)
	}
	cleanupMacJpg()
	if _, err := os.Stat(gotMacJpg); !os.IsNotExist(err) {
		t.Fatalf("cleanup should remove temp PNG %q", gotMacJpg)
	}

	// WebP MUST be transcoded to a valid temp PNG on BOTH windows and darwin (#414)
	for _, goos := range []string{"windows", "darwin"} {
		got, cleanup, err := prepareClipboardImagePath(webpPath, goos)
		if err != nil {
			t.Fatalf("webp on %s: %v", goos, err)
		}
		if got == webpPath {
			t.Fatalf("webp on %s: must transcode to temp PNG instead of passing WebP directly", goos)
		}
		raw, rErr := os.ReadFile(got)
		if rErr != nil {
			t.Fatalf("read transcoded png on %s: %v", goos, rErr)
		}
		if !bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G'}) {
			t.Fatalf("webp on %s: expected PNG header, got %x", goos, raw[:min(8, len(raw))])
		}
		if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
			t.Fatalf("webp on %s: transcoded file failed png.Decode: %v", goos, err)
		}
		cleanup()
		if _, err := os.Stat(got); !os.IsNotExist(err) {
			t.Fatalf("webp on %s: cleanup did not delete %q", goos, got)
		}
	}
}
