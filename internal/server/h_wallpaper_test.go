package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
)

func writeWallpaperTestPNG(t *testing.T, path string, w, h int, c color.NRGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png %s: %v", path, err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write png %s: %v", path, err)
	}
}

func writeWallpaperTestJPEG(t *testing.T, path string, w, h int, c color.NRGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatalf("encode jpeg %s: %v", path, err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write jpeg %s: %v", path, err)
	}
}

func TestWallpaperMockupAspectsAndBackdrops(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	worksDir := settings.Get().WorksDir
	srcDir := filepath.Join(worksDir, "wp_src")

	// 5 visually distinct wallpapers so we can assert every device screen renders its own wallpaper
	pcPath := filepath.Join(srcDir, "pc.png")
	laptopPath := filepath.Join(srcDir, "laptop.jpg")
	padPath := filepath.Join(srcDir, "pad.png")
	phonePath := filepath.Join(srcDir, "phone.png")
	watchPath := filepath.Join(srcDir, "watch.png")

	writeWallpaperTestPNG(t, pcPath, 320, 180, color.NRGBA{210, 65, 50, 255})     // vermilion red
	writeWallpaperTestJPEG(t, laptopPath, 300, 200, color.NRGBA{45, 165, 95, 255}) // emerald green
	writeWallpaperTestPNG(t, padPath, 240, 180, color.NRGBA{50, 110, 215, 255})   // cobalt blue
	writeWallpaperTestPNG(t, phonePath, 180, 320, color.NRGBA{235, 180, 45, 255}) // warm amber
	writeWallpaperTestPNG(t, watchPath, 160, 200, color.NRGBA{165, 70, 200, 255}) // violet

	slots := []map[string]any{
		{"id": "pc_desktop", "device": "pc", "label": "台式宽屏", "imagePath": pcPath},
		{"id": "laptop", "device": "laptop", "label": "笔记本", "imagePath": laptopPath},
		{"id": "pad", "device": "pad", "label": "平板 Pad", "imagePath": padPath},
		{"id": "phone", "device": "phone", "label": "手机", "imagePath": phonePath},
		{"id": "watch", "device": "watch", "label": "手表", "imagePath": watchPath},
	}

	cases := []struct {
		aspect   string
		backdrop string
		wantW    int
		wantH    int
	}{
		{"4:3", "auto", 2000, 1500},
		{"3:4", "light", 1500, 2000},
		{"16:9", "dark", 2400, 1350},
	}

	var lightCornerLum, darkCornerLum uint32

	for _, tc := range cases {
		rr := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/mockup", map[string]any{
			"suiteId":  "ws_autumn_cat",
			"title":    "秋日治愈猫咪书房",
			"aspect":   tc.aspect,
			"backdrop": tc.backdrop,
			"slots":    slots,
		})
		if rr.Code != http.StatusOK {
			t.Fatalf("mockup %s/%s failed: %d %s", tc.aspect, tc.backdrop, rr.Code, rr.Body.String())
		}
		var resp struct {
			Path        string `json:"path"`
			URL         string `json:"url"`
			Width       int    `json:"width"`
			Height      int    `json:"height"`
			DeviceCount int    `json:"deviceCount"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal mockup resp: %v", err)
		}
		if resp.Width != tc.wantW || resp.Height != tc.wantH {
			t.Fatalf("aspect %s: got %dx%d, want %dx%d", tc.aspect, resp.Width, resp.Height, tc.wantW, tc.wantH)
		}
		if resp.DeviceCount != 5 {
			t.Fatalf("aspect %s: got deviceCount=%d, want 5", tc.aspect, resp.DeviceCount)
		}
		if !strings.HasPrefix(resp.URL, "/files/local?p=") {
			t.Fatalf("unexpected url format: %q", resp.URL)
		}

		// Verify the returned URL is directly servable and decodes cleanly to exact PNG dimensions
		rrImg := doReq(t, h, srv.Token, http.MethodGet, resp.URL, nil)
		if rrImg.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", resp.URL, rrImg.Code)
		}
		img, err := png.Decode(bytes.NewReader(rrImg.Body.Bytes()))
		if err != nil {
			t.Fatalf("decode mockup png: %v", err)
		}
		if img.Bounds().Dx() != tc.wantW || img.Bounds().Dy() != tc.wantH {
			t.Fatalf("decoded png size %dx%d != %dx%d", img.Bounds().Dx(), img.Bounds().Dy(), tc.wantW, tc.wantH)
		}

		// Sample corner backdrop luminance
		cr, cg, cb, _ := img.At(20, 20).RGBA()
		lum := (cr>>8 + cg>>8 + cb>>8) / 3
		if tc.backdrop == "light" {
			lightCornerLum = lum
		}
		if tc.backdrop == "dark" {
			darkCornerLum = lum
		}

		// Sample the center of each device screen and assert distinct dominant channels
		_, _, _, placements := mockupLayoutForAspect(tc.aspect)
		checkDominant := func(dev string, wantDominant string) {
			pl := placements[dev]
			// Sample center (avoid top lock-screen clock on phone by sampling lower-mid)
			sx, sy := int(pl.cx), int(pl.cy)
			if dev == "phone" {
				sy = int(pl.cy + pl.screenH*0.18)
			}
			r16, g16, b16, a16 := img.At(sx, sy).RGBA()
			r8, g8, b8, a8 := r16>>8, g16>>8, b16>>8, a16>>8
			if a8 != 255 {
				t.Fatalf("%s/%s device %s alpha=%d", tc.aspect, tc.backdrop, dev, a8)
			}
			switch wantDominant {
			case "red":
				if !(r8 > g8+80 && r8 > b8+80) {
					t.Fatalf("%s/%s device %s expected red-dominant, got rgb(%d,%d,%d)", tc.aspect, tc.backdrop, dev, r8, g8, b8)
				}
			case "green":
				if !(g8 > r8+50 && g8 > b8+30) {
					t.Fatalf("%s/%s device %s expected green-dominant, got rgb(%d,%d,%d)", tc.aspect, tc.backdrop, dev, r8, g8, b8)
				}
			case "blue":
				if !(b8 > r8+80 && b8 > g8+50) {
					t.Fatalf("%s/%s device %s expected blue-dominant, got rgb(%d,%d,%d)", tc.aspect, tc.backdrop, dev, r8, g8, b8)
				}
			case "amber":
				if !(r8 > b8+100 && g8 > b8+60) {
					t.Fatalf("%s/%s device %s expected amber-dominant, got rgb(%d,%d,%d)", tc.aspect, tc.backdrop, dev, r8, g8, b8)
				}
			case "violet":
				if !(r8 > g8+40 && b8 > g8+60) {
					t.Fatalf("%s/%s device %s expected violet-dominant, got rgb(%d,%d,%d)", tc.aspect, tc.backdrop, dev, r8, g8, b8)
				}
			}
		}
		checkDominant("pc", "red")
		checkDominant("laptop", "green")
		checkDominant("pad", "blue")
		checkDominant("phone", "amber")
		checkDominant("watch", "violet")
	}

	if !(lightCornerLum > 190 && darkCornerLum < 60) {
		t.Fatalf("expected light backdrop bright (>190) and dark backdrop deep (<60), got light=%d dark=%d", lightCornerLum, darkCornerLum)
	}
}

func TestWallpaperMockupPartialMasterFallbackAndSuiteIDSanitize(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	worksDir := settings.Get().WorksDir
	masterPath := filepath.Join(worksDir, "wp_partial", "master.png")
	phonePath := filepath.Join(worksDir, "wp_partial", "phone.png")
	phoneHomePath := filepath.Join(worksDir, "wp_partial", "phone_home.png")
	writeWallpaperTestPNG(t, masterPath, 256, 144, color.NRGBA{60, 140, 180, 255})
	writeWallpaperTestPNG(t, phonePath, 144, 256, color.NRGBA{230, 120, 60, 255})
	writeWallpaperTestPNG(t, phoneHomePath, 144, 256, color.NRGBA{90, 190, 120, 255})

	// 1. Partial slots without masterImagePath -> renders only sent devices with real images
	rrPartial := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/mockup", map[string]any{
		"suiteId": "../../escape_attempt",
		"aspect":  "4:3",
		"slots": []map[string]any{
			{"id": "pc_desktop", "device": "pc", "imagePath": masterPath},
			{"id": "phone", "device": "phone", "imagePath": phonePath},
		},
	})
	if rrPartial.Code != http.StatusOK {
		t.Fatalf("partial mockup failed: %d %s", rrPartial.Code, rrPartial.Body.String())
	}
	var pResp struct {
		Path        string `json:"path"`
		DeviceCount int    `json:"deviceCount"`
	}
	_ = json.Unmarshal(rrPartial.Body.Bytes(), &pResp)
	if pResp.DeviceCount != 2 {
		t.Fatalf("expected deviceCount=2 for 2 slots without master, got %d", pResp.DeviceCount)
	}
	wpRoot, _ := filepath.Abs(filepath.Join(worksDir, "wallpapers"))
	if !strings.HasPrefix(strings.ToLower(pResp.Path), strings.ToLower(wpRoot+string(os.PathSeparator))) {
		t.Fatalf("suiteId traversal escaped wallpapers dir: %s (root %s)", pResp.Path, wpRoot)
	}

	// 2. Partial slots WITH masterImagePath + Blogger 2-phone mix -> fills all 5 devices cleanly
	rrMaster := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/mockup", map[string]any{
		"suiteId":         "blogger_suite",
		"masterImagePath": masterPath,
		"slots": []map[string]any{
			{"id": "phone_lock", "device": "phone", "imagePath": phonePath},
			{"id": "phone_home", "device": "phone", "imagePath": phoneHomePath},
		},
	})
	if rrMaster.Code != http.StatusOK {
		t.Fatalf("master fallback mockup failed: %d %s", rrMaster.Code, rrMaster.Body.String())
	}
	var mResp struct {
		DeviceCount int `json:"deviceCount"`
	}
	_ = json.Unmarshal(rrMaster.Body.Bytes(), &mResp)
	if mResp.DeviceCount != 5 {
		t.Fatalf("expected deviceCount=5 with master fallback, got %d", mResp.DeviceCount)
	}
}

func TestWallpaperExportZipExactResizeAndClamp(t *testing.T) {
	// Verify high-res clamp safety preserves aspect ratio and caps at 5120x5120
	if cw, ch := clampWallpaperExportDims(7680, 4320); cw != 5120 || ch != 2880 {
		t.Fatalf("8K clamp got %dx%d, want 5120x2880", cw, ch)
	}
	if cw, ch := clampWallpaperExportDims(9000, 9000); cw != 5120 || ch != 5120 {
		t.Fatalf("square clamp got %dx%d, want 5120x5120", cw, ch)
	}
	if cw, ch := clampWallpaperExportDims(3840, 2160); cw != 3840 || ch != 2160 {
		t.Fatalf("4K passthrough got %dx%d, want 3840x2160", cw, ch)
	}

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()
	srv.nowFn = func() time.Time { return time.Date(2026, 5, 1, 12, 0, 0, 0, time.Local) }

	worksDir := settings.Get().WorksDir
	srcDir := filepath.Join(worksDir, "wp_export_src")
	mockupPath := filepath.Join(srcDir, "mockup.png")
	aiMockupPath := filepath.Join(srcDir, "ai_mockup.jpg")
	pcPath := filepath.Join(srcDir, "pc.png")
	padPath := filepath.Join(srcDir, "pad.png")
	phonePath := filepath.Join(srcDir, "phone.png")

	writeWallpaperTestPNG(t, mockupPath, 400, 300, color.NRGBA{220, 210, 200, 255})
	writeWallpaperTestJPEG(t, aiMockupPath, 400, 300, color.NRGBA{200, 190, 180, 255})
	writeWallpaperTestPNG(t, pcPath, 500, 400, color.NRGBA{180, 60, 60, 255})
	writeWallpaperTestPNG(t, padPath, 500, 500, color.NRGBA{60, 120, 200, 255})
	writeWallpaperTestPNG(t, phonePath, 400, 400, color.NRGBA{60, 180, 110, 255})

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/export", map[string]any{
		"suiteName":     "秋日:治愈/猫咪*书房",
		"mode":          "zip",
		"exactResize":   true,
		"includeMockup": true,
		"mockupPath":    mockupPath,
		"aiMockupPath":  aiMockupPath,
		"items": []map[string]any{
			{"id": "pc_desktop", "label": "台式宽屏", "imagePath": pcPath, "targetWidth": 640, "targetHeight": 360},
			{"id": "pad", "label": "平板/Pad", "imagePath": padPath, "targetWidth": 400, "targetHeight": 300},
			{"id": "phone", "label": "手机锁屏", "imagePath": phonePath, "targetWidth": 270, "targetHeight": 480},
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("wallpaper export zip failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK          bool   `json:"ok"`
		Mode        string `json:"mode"`
		Count       int    `json:"count"`
		Path        string `json:"path"`
		FileName    string `json:"fileName"`
		DownloadURL string `json:"downloadUrl"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal export resp: %v", err)
	}
	if !resp.OK || resp.Mode != "zip" || resp.Count != 5 {
		t.Fatalf("unexpected export response: %+v", resp)
	}
	if !strings.HasPrefix(resp.DownloadURL, "/api/images/export-download?token=") {
		t.Fatalf("unexpected downloadUrl: %q", resp.DownloadURL)
	}

	// Download ZIP via registered export-download token and inspect entries & exact pixel sizes
	rrDL := doReq(t, h, srv.Token, http.MethodGet, resp.DownloadURL, nil)
	if rrDL.Code != http.StatusOK {
		t.Fatalf("export-download returned %d: %s", rrDL.Code, rrDL.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(rrDL.Body.Bytes()), int64(rrDL.Body.Len()))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	if len(zr.File) != 5 {
		t.Fatalf("zip entry count=%d, want 5", len(zr.File))
	}

	wantDims := map[string][2]int{
		"00_五件套多设备展示首图.png": {400, 300},
		"00_AI实景桌搭展示图.png":  {400, 300},
		"01_台式宽屏_640x360.png": {640, 360},
		"02_平板_Pad_400x300.png": {400, 300},
		"03_手机锁屏_270x480.png": {270, 480},
	}
	for _, f := range zr.File {
		want, ok := wantDims[f.Name]
		if !ok {
			t.Fatalf("unexpected zip entry filename: %q", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		img, err := png.Decode(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("decode png entry %s: %v", f.Name, err)
		}
		if img.Bounds().Dx() != want[0] || img.Bounds().Dy() != want[1] {
			t.Fatalf("entry %s size=%dx%d, want %dx%d", f.Name, img.Bounds().Dx(), img.Bounds().Dy(), want[0], want[1])
		}
		delete(wantDims, f.Name)
	}
	if len(wantDims) != 0 {
		t.Fatalf("missing expected zip entries: %+v", wantDims)
	}
}

func TestWallpaperExportLosslessGuardAndDirectoryModes(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	worksDir := settings.Get().WorksDir
	runDir := filepath.Join(worksDir, "wp_lossless_run")
	thumbPath := filepath.Join(runDir, ".thumbs", "01.jpg")
	origPath := filepath.Join(runDir, "01.png")
	previewPath := filepath.Join(runDir, "02_preview.webp")
	orig2Path := filepath.Join(runDir, "02.png")

	// Tiny thumbnails vs full-resolution originals
	writeWallpaperTestJPEG(t, thumbPath, 64, 64, color.NRGBA{10, 10, 10, 255})
	writeWallpaperTestPNG(t, origPath, 320, 180, color.NRGBA{200, 90, 50, 255})
	writeWallpaperTestPNG(t, previewPath, 64, 64, color.NRGBA{20, 20, 20, 255})
	writeWallpaperTestPNG(t, orig2Path, 240, 180, color.NRGBA{50, 160, 210, 255})

	orig1Bytes, err := os.ReadFile(origPath)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Export mode="downloads" with exactResize=false must upgrade previews to lossless originals
	dlDir := t.TempDir()
	prevDL := userDownloadsDirOverride
	userDownloadsDirOverride = dlDir
	t.Cleanup(func() { userDownloadsDirOverride = prevDL })

	rrDL := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/export", map[string]any{
		"suiteName":     "无损检测套装",
		"mode":          "downloads",
		"exactResize":   false,
		"includeMockup": false,
		"items": []map[string]any{
			{"id": "pc", "label": "台式宽屏", "imagePath": thumbPath},
			{"id": "pad", "label": "平板", "imagePath": previewPath},
		},
	})
	if rrDL.Code != http.StatusOK {
		t.Fatalf("downloads export failed: %d %s", rrDL.Code, rrDL.Body.String())
	}
	var dlResp struct {
		OK    bool   `json:"ok"`
		Count int    `json:"count"`
		Path  string `json:"path"`
	}
	_ = json.Unmarshal(rrDL.Body.Bytes(), &dlResp)
	if !dlResp.OK || dlResp.Count != 2 {
		t.Fatalf("unexpected downloads resp: %+v", dlResp)
	}
	got1, err := os.ReadFile(filepath.Join(dlResp.Path, "01_台式宽屏.png"))
	if err != nil {
		t.Fatalf("expected upgraded lossless 01_台式宽屏.png: %v", err)
	}
	if !bytes.Equal(got1, orig1Bytes) {
		t.Fatalf("expected lossless original bytes copied verbatim (got %d bytes, want %d)", len(got1), len(orig1Bytes))
	}

	// 2. Export mode="pick_dir" canceled by user returns {ok: false, canceled: true}
	host := &mockSaveHost{pickDir: ""}
	srv.Host = host
	rrCancel := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/export", map[string]any{
		"suiteName": "取消测试",
		"mode":      "pick_dir",
		"items":     []map[string]any{{"id": "pc", "label": "台式宽屏", "imagePath": origPath}},
	})
	if rrCancel.Code != http.StatusOK {
		t.Fatalf("pick_dir cancel status=%d %s", rrCancel.Code, rrCancel.Body.String())
	}
	var cancelResp map[string]any
	_ = json.Unmarshal(rrCancel.Body.Bytes(), &cancelResp)
	if cancelResp["ok"] != false || cancelResp["canceled"] != true {
		t.Fatalf("expected {ok:false, canceled:true}, got %+v", cancelResp)
	}

	// 3. Export mode="pick_dir" with valid picked dir saves files and reveals
	picked := filepath.Join(t.TempDir(), "chosen")
	host.pickDir = picked
	rrPick := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/export", map[string]any{
		"suiteName":   "目录导出",
		"mode":        "pick_dir",
		"exactResize": true,
		"reveal":      true,
		"items":       []map[string]any{{"id": "pc", "label": "台式宽屏", "imagePath": origPath, "targetWidth": 320, "targetHeight": 180}},
	})
	if rrPick.Code != http.StatusOK {
		t.Fatalf("pick_dir export failed: %d %s", rrPick.Code, rrPick.Body.String())
	}
	if _, err := os.Stat(filepath.Join(picked, "01_台式宽屏_320x180.png")); err != nil {
		t.Fatalf("missing exported file in picked dir: %v", err)
	}
	if len(host.openedPaths) != 1 || host.openedPaths[0] != picked {
		t.Fatalf("expected reveal to open %q, got %+v", picked, host.openedPaths)
	}
}

func TestWallpaperPathValidationAndMissingFiles(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	// Create a file OUTSIDE allowed roots
	outside := filepath.Join(t.TempDir(), "secret.png")
	writeWallpaperTestPNG(t, outside, 64, 64, color.NRGBA{100, 100, 100, 255})

	// 1. Mockup rejects outside path with 403
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/mockup", map[string]any{
		"slots": []map[string]any{{"id": "pc", "device": "pc", "imagePath": outside}},
	})
	if rr1.Code != http.StatusForbidden {
		t.Fatalf("mockup outside slot expected 403, got %d %s", rr1.Code, rr1.Body.String())
	}

	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/mockup", map[string]any{
		"masterImagePath": outside,
	})
	if rr2.Code != http.StatusForbidden {
		t.Fatalf("mockup outside masterImagePath expected 403, got %d %s", rr2.Code, rr2.Body.String())
	}

	// 2. Export rejects outside path with 403
	rr3 := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/export", map[string]any{
		"mode":  "zip",
		"items": []map[string]any{{"id": "pc", "label": "pc", "imagePath": outside}},
	})
	if rr3.Code != http.StatusForbidden {
		t.Fatalf("export outside item expected 403, got %d %s", rr3.Code, rr3.Body.String())
	}

	rr4 := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/export", map[string]any{
		"mode":          "zip",
		"includeMockup": true,
		"mockupPath":    outside,
	})
	if rr4.Code != http.StatusForbidden {
		t.Fatalf("export outside mockupPath expected 403, got %d %s", rr4.Code, rr4.Body.String())
	}

	// 3. Missing local files inside allowed root return 400
	missing := filepath.Join(settings.Get().WorksDir, "does_not_exist.png")
	rr5 := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/mockup", map[string]any{
		"slots": []map[string]any{{"id": "pc", "device": "pc", "imagePath": missing}},
	})
	if rr5.Code != http.StatusBadRequest {
		t.Fatalf("mockup missing file expected 400, got %d %s", rr5.Code, rr5.Body.String())
	}

	rr6 := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/export", map[string]any{
		"mode":  "zip",
		"items": []map[string]any{{"id": "pc", "label": "pc", "imagePath": missing}},
	})
	if rr6.Code != http.StatusBadRequest {
		t.Fatalf("export missing file expected 400, got %d %s", rr6.Code, rr6.Body.String())
	}
}

func TestWallpaperRemoteURLSSRFGuard(t *testing.T) {
	blockedURLs := []string{
		"http://127.0.0.1:8080/a.png",
		"http://127.0.1.1/a.png",
		"http://[::1]:8080/a.png",
		"http://localhost:18999/a.png",
		"http://sub.localhost/a.png",
		"http://10.0.0.1/a.png",
		"http://172.16.0.1/a.png",
		"http://172.31.255.254/a.png",
		"http://192.168.1.10/a.png",
		"http://[fc00::1]/a.png",
		"http://[fd12:3456::1]/a.png",
		"http://169.254.169.254/latest/meta-data/",
		"http://[fe80::1]/a.png",
		"http://0.0.0.0/a.png",
	}
	for _, u := range blockedURLs {
		if err := validateWallpaperRemoteURL(context.Background(), u); err == nil {
			t.Fatalf("expected SSRF guard to reject %q, but got nil", u)
		}
	}

	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	// End-to-end 403 rejection on both /api/wallpaper/mockup and /api/wallpaper/export
	rrMockup := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/mockup", map[string]any{
		"slots": []map[string]any{
			{"id": "pc", "device": "pc", "remoteUrl": "http://127.0.0.1:18999/secret.png"},
		},
	})
	if rrMockup.Code != http.StatusForbidden {
		t.Fatalf("mockup loopback remoteUrl expected 403, got %d %s", rrMockup.Code, rrMockup.Body.String())
	}

	rrExport := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/export", map[string]any{
		"mode": "zip",
		"items": []map[string]any{
			{"id": "pc", "label": "台式宽屏", "remoteUrl": "http://169.254.169.254/latest/meta-data/"},
		},
	})
	if rrExport.Code != http.StatusForbidden {
		t.Fatalf("export metadata remoteUrl expected 403, got %d %s", rrExport.Code, rrExport.Body.String())
	}

	rrPrivate := doReq(t, h, srv.Token, http.MethodPost, "/api/wallpaper/export", map[string]any{
		"mode": "zip",
		"items": []map[string]any{
			{"id": "pc", "label": "台式宽屏", "remoteUrl": "http://192.168.1.1/internal.png"},
		},
	})
	if rrPrivate.Code != http.StatusForbidden {
		t.Fatalf("export private RFC1918 remoteUrl expected 403, got %d %s", rrPrivate.Code, rrPrivate.Body.String())
	}
}

func TestWallpaperMockupPhoneWatchSeparation(t *testing.T) {
	for _, aspect := range []string{"4:3", "3:4", "16:9"} {
		canvasW, _, _, placements := mockupLayoutForAspect(aspect)
		ph := placements["phone"]
		wt := placements["watch"]

		phoneBezel := math.Max(10, ph.screenW*0.044)
		phoneRight := ph.cx + (ph.screenW+phoneBezel*2)*0.5 + 4.5 // includes outer rim + side button

		watchBezel := math.Max(11, wt.screenW*0.085)
		watchBodyW := wt.screenW + watchBezel*2
		watchLeft := wt.cx - watchBodyW*0.5 - 3.5
		watchRight := wt.cx + watchBodyW*0.5 + math.Max(9, watchBodyW*0.072) + 2

		gap := watchLeft - phoneRight
		if gap < 14 {
			t.Fatalf("aspect %s: phone-to-watch horizontal gap=%.1fpx, want >= 14px", aspect, gap)
		}
		if float64(canvasW)-watchRight < 60 {
			t.Fatalf("aspect %s: watch right margin=%.1fpx, want >= 60px", aspect, float64(canvasW)-watchRight)
		}
	}
}
