package server

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/store"
)

func TestServeLocalAllowsDBRegisteredHistoricalImageOutsideLegacyDirs(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	// Create an outside historical folder NOT in WorksDir or LegacyWorksDirs.
	outsideDir := t.TempDir()
	regImg := filepath.Join(outsideDir, "historical_work.png")
	unregImg := filepath.Join(outsideDir, "unregistered_other.png")
	secretTxt := filepath.Join(outsideDir, "secret.txt")

	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	if err := os.WriteFile(regImg, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unregImg, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretTxt, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Register only regImg (and even try registering secretTxt to verify extension gate).
	run := &store.Run{
		ID:     "run_hist_860",
		Mode:   "single",
		Title:  "历史迁移前作品",
		Status: "done",
		Dir:    outsideDir,
	}
	imgs := []store.Image{
		{
			ID:     "img_hist_860",
			RunID:  run.ID,
			Idx:    0,
			Status: "done",
			Path:   regImg,
			Thumb:  regImg,
		},
		{
			ID:     "img_bad_ext_860",
			RunID:  run.ID,
			Idx:    1,
			Status: "done",
			Path:   secretTxt,
		},
	}
	if err := srv.DB.InsertRun(run, imgs); err != nil {
		t.Fatal(err)
	}

	// 1. Registered historical image outside LegacyWorksDirs must return 200 OK.
	rrOK := doReq(t, h, srv.Token, http.MethodGet, "/files/local?p="+url.QueryEscape(regImg), nil)
	if rrOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for DB-registered historical image, got %d: %s", rrOK.Code, rrOK.Body.String())
	}

	// 2. Unregistered image in the exact same outside folder must remain 403 Forbidden.
	rrUnreg := doReq(t, h, srv.Token, http.MethodGet, "/files/local?p="+url.QueryEscape(unregImg), nil)
	if rrUnreg.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unregistered outside image, got %d", rrUnreg.Code)
	}

	// 3. Non-media file must ALWAYS remain 403 Forbidden even if referenced in DB.
	rrTxt := doReq(t, h, srv.Token, http.MethodGet, "/files/local?p="+url.QueryEscape(secretTxt), nil)
	if rrTxt.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-media file, got %d", rrTxt.Code)
	}
}
