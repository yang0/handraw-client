package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/store"
)

// TestStyleCoverGuardRejectsMissingOrCorruptCovers verifies #893:
//   1. cleanLocalImageList drops nonexistent and corrupted local paths.
//   2. POST /api/mine/styles with requireCover=true rejects empty, nonexistent, and corrupted covers.
//   3. GET /api/mine/styles strips dead local cover paths immediately (no 404 thumbnail)
//      and heals missing covers asynchronously from remoteImageUrl into durable local storage.
func TestStyleCoverGuardRejectsMissingOrCorruptCovers(t *testing.T) {
	pngBytes := tinyPNG(t)
	tmpDir := t.TempDir()
	goodPath := filepath.Join(tmpDir, "valid.png")
	badPath := filepath.Join(tmpDir, "corrupt.png")
	missingPath := filepath.Join(tmpDir, "does-not-exist.png")
	if err := os.WriteFile(goodPath, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPath, []byte("not-a-real-image-file"), 0o644); err != nil {
		t.Fatal(err)
	}

	var remoteDownloads atomic.Int32
	const remoteCoverPath = "/api/library/assets/heal-cover-893/image"
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == remoteCoverPath && r.Method == http.MethodGet {
			remoteDownloads.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	_ = secrets.Set(secrets.SiteToken, "hwt_test_cover_guard")
	h := srv.Handler()

	// 1. requireCover=true rejects empty, missing, and corrupted covers cleanly.
	for _, tc := range []struct {
		name  string
		image string
	}{
		{name: "empty", image: ""},
		{name: "missing", image: missingPath},
		{name: "corrupt", image: badPath},
	} {
		rr := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
			"name":         "测试画风-" + tc.name,
			"traits":       "温润棉纸水彩笔触",
			"image":        tc.image,
			"requireCover": true,
		})
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("case %s: expected 400 when requireCover=true, got %d %s", tc.name, rr.Code, rr.Body.String())
		}
	}

	// 2. Valid cover succeeds with requireCover=true.
	rrOK := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"name":         "暖纸淡彩",
		"traits":       "温润棉纸水彩笔触",
		"image":        goodPath,
		"requireCover": true,
	})
	if rrOK.Code != http.StatusOK {
		t.Fatalf("valid cover expected 200, got %d %s", rrOK.Code, rrOK.Body.String())
	}

	// 3. Seed a legacy style whose local cover file was deleted on disk, but remoteImageUrl is valid.
	st := resources.Style{
		Number:         "MY-S-099",
		NameZh:         "自愈测试画风",
		GenerationName: "自愈测试画风",
		Traits:         "水墨勾线与淡雅矿物色",
		Image:          missingPath,
		Images:         []string{missingPath},
		RemoteImageURL: remoteCoverPath,
		Source:         "mine",
	}
	raw, _ := json.Marshal(st)
	if err := srv.DB.PutDoc(&store.Doc{
		Kind: "style",
		ID:   "mine:heal-893",
		Name: st.NameZh,
		Data: raw,
	}); err != nil {
		t.Fatalf("seed broken local cover style: %v", err)
	}

	// First GET /api/mine/styles must NEVER leak the dead local path, and triggers async heal.
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/mine/styles", nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("GET /api/mine/styles failed: %d %s", rrList.Code, rrList.Body.String())
	}
	var listResp struct {
		Items []struct {
			DocID          string   `json:"docId"`
			Image          string   `json:"image"`
			Images         []string `json:"images"`
			RemoteImageURL string   `json:"remoteImageUrl"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rrList.Body.Bytes(), &listResp)
	found := false
	for _, it := range listResp.Items {
		if it.DocID == "mine:heal-893" {
			found = true
			if it.Image == missingPath {
				t.Fatalf("dead local cover path must be stripped from GET /api/mine/styles")
			}
			if it.RemoteImageURL != remoteCoverPath {
				t.Fatalf("expected remoteImageUrl preserved for fallback, got %q", it.RemoteImageURL)
			}
		}
	}
	if !found {
		t.Fatalf("seeded style mine:heal-893 not returned")
	}

	// Wait briefly for background heal to re-download into library/uploads and persist back to DB.
	deadline := time.Now().Add(3 * time.Second)
	var healedPath string
	for time.Now().Before(deadline) {
		if d, err := srv.DB.GetDoc("style", "mine:heal-893"); err == nil {
			var cur resources.Style
			if json.Unmarshal(d.Data, &cur) == nil && cur.Image != "" && cur.Image != missingPath && isValidLocalCoverFile(cur.Image) {
				healedPath = cur.Image
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	if healedPath == "" {
		t.Fatalf("expected dead local cover to self-heal from remoteImageUrl, downloads=%d", remoteDownloads.Load())
	}
	if !strings.Contains(filepath.ToSlash(healedPath), "/library/uploads/") {
		t.Fatalf("expected healed cover stored under library/uploads, got %q", healedPath)
	}
}
