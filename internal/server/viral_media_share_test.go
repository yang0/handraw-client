package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
)

type mediaRecordingHost struct {
	nopHost
	copiedImage string
	copiedFile  string
	draggedFile string
}

func (h *mediaRecordingHost) CopyImage(p string) error {
	h.copiedImage = p
	return nil
}

func (h *mediaRecordingHost) CopyFile(p string) error {
	h.copiedFile = p
	return nil
}

func (h *mediaRecordingHost) StartFileDrag(p string) (bool, error) {
	h.draggedFile = p
	return true, nil
}

func TestViralCopyDragAndDownloadMedia(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	rec := &mediaRecordingHost{}
	s.Host = rec
	h := s.Handler()

	// Create local fixtures inside appdir.ViralMedia()
	vDir := appdir.ViralMedia()
	imgPath := filepath.Join(vDir, "demo.png")
	vidPath := filepath.Join(vDir, "demo.mp4")
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\nfake"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vidPath, []byte("ftypisomdemo"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Copy local image via /files/local URL
	rrImg := doReq(t, h, s.Token, "POST", "/api/viral/copy-media", map[string]any{
		"url":  "/files/local?p=" + imgPath,
		"kind": "image",
	})
	if rrImg.Code != 200 || rec.copiedImage != imgPath {
		t.Fatalf("copy image mismatch: code=%d body=%s copiedImage=%q", rrImg.Code, rrImg.Body.String(), rec.copiedImage)
	}

	// 2. Copy local video (uses CopyFile -> CF_HDROP / POSIX file)
	rrVid := doReq(t, h, s.Token, "POST", "/api/viral/copy-media", map[string]any{
		"path": vidPath,
		"kind": "video",
	})
	if rrVid.Code != 200 || rec.copiedFile != vidPath {
		t.Fatalf("copy video mismatch: code=%d body=%s copiedFile=%q", rrVid.Code, rrVid.Body.String(), rec.copiedFile)
	}

	// 3. Drag local video triggers Host.StartFileDrag
	rrDrag := doReq(t, h, s.Token, "POST", "/api/viral/drag-media", map[string]any{
		"path": vidPath,
		"kind": "video",
	})
	if rrDrag.Code != 200 || rec.draggedFile != vidPath {
		t.Fatalf("drag video mismatch: code=%d body=%s dragged=%q", rrDrag.Code, rrDrag.Body.String(), rec.draggedFile)
	}

	// 4. Reject arbitrary outside file paths (security guard)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	rrEsc := doReq(t, h, s.Token, "POST", "/api/viral/copy-media", map[string]any{
		"path": outside,
		"kind": "image",
	})
	if rrEsc.Code != 400 {
		t.Fatalf("expected 400 for outside path, got %d %s", rrEsc.Code, rrEsc.Body.String())
	}

	// 5. Remote cover caching + media-download endpoint
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nremotebytes"))
	}))
	defer imgSrv.Close()

	// Note: 127.0.0.1 is rejected by isSafePublicCoverURL SSRF guard unless tested with allowed path,
	// so verify media-download on local path and attachment headers:
	rrDl := doReq(t, h, s.Token, "GET", "/api/viral/media-download?path="+vidPath+"&kind=video&name=实测视频", nil)
	if rrDl.Code != 200 {
		t.Fatalf("media-download failed: %d %s", rrDl.Code, rrDl.Body.String())
	}
	if cd := rrDl.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("expected attachment Content-Disposition, got %q", cd)
	}
	var prepResp map[string]any
	rrPrep := doReq(t, h, s.Token, "POST", "/api/viral/prepare-media", map[string]any{
		"path": vidPath,
		"kind": "video",
	})
	if rrPrep.Code != 200 {
		t.Fatalf("prepare-media failed: %d %s", rrPrep.Code, rrPrep.Body.String())
	}
	_ = json.Unmarshal(rrPrep.Body.Bytes(), &prepResp)
	if prepResp["path"] != vidPath || prepResp["filename"] != "demo.mp4" {
		t.Fatalf("unexpected prepare-media response: %+v", prepResp)
	}
}
