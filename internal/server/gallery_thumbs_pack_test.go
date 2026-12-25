package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
)

func makeTestThumbsZip(t *testing.T, version string, files map[string][]byte) ([]byte, string, map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hashes := make(map[string]string, len(files))
	for rel, data := range files {
		sum := sha256.Sum256(data)
		hashes[rel] = hex.EncodeToString(sum[:])[:16]
	}
	manifestBytes, err := json.Marshal(galleryThumbsManifest{
		Version: version,
		Width:   480,
		Count:   len(files),
		Files:   hashes,
	})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	mw, err := zw.Create("manifest.json")
	if err != nil {
		t.Fatalf("create manifest.json: %v", err)
	}
	_, _ = mw.Write(manifestBytes)
	for rel, data := range files {
		hdr := &zip.FileHeader{Name: rel, Method: zip.Store}
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create %s: %v", rel, err)
		}
		_, _ = fw.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), hashes
}

func makeTaggedPNG(t *testing.T, tag byte) []byte {
	t.Helper()
	b := append([]byte(nil), tinyPNG(t)...)
	// Append harmless trailing comment bytes after IEND so each variant has distinct content/hash.
	return append(b, 'T', 'A', 'G', tag)
}

func TestGalleryThumbsPackSeedAndThreeLayerLookup(t *testing.T) {
	imgA := makeTaggedPNG(t, 'A')
	imgNew := makeTaggedPNG(t, 'N')
	imgUpdated := makeTaggedPNG(t, 'U')
	imgHiRes := makeTaggedPNG(t, 'H')

	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/images/") {
			http.NotFound(w, r)
			return
		}
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		if r.URL.Query().Get("w") == "960" {
			_, _ = w.Write(imgHiRes)
			return
		}
		if strings.HasSuffix(r.URL.Path, "FA-999.webp") {
			_, _ = w.Write(imgNew)
			return
		}
		_, _ = w.Write(imgUpdated)
	}))
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	h := srv.Handler()

	// Create a bundled gallery-thumbs.pak in a temp installer resources/ dir and seed into appdir.Root().
	bundledPath := filepath.Join(t.TempDir(), galleryThumbsResourcesDir, galleryThumbsFilename)
	if err := os.MkdirAll(filepath.Dir(bundledPath), 0o755); err != nil {
		t.Fatal(err)
	}
	zipBytes, _, _ := makeTestThumbsZip(t, "2026.12.05.1", map[string][]byte{
		"images/individual/FA/FA-001.webp": imgA,
	})
	if err := os.WriteFile(bundledPath, zipBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	pack := newGalleryThumbsPack(filepath.Join(appdir.Root(), galleryThumbsFilename))
	t.Cleanup(func() { _ = pack.Close() })
	seeded, err := pack.SeedFrom(bundledPath)
	if err != nil || !seeded {
		t.Fatalf("expected initial SeedFrom=true, got seeded=%v err=%v", seeded, err)
	}
	// Same version must not re-copy.
	seededAgain, err := pack.SeedFrom(bundledPath)
	if err != nil || seededAgain {
		t.Fatalf("expected second SeedFrom=false for same version, got seeded=%v err=%v", seededAgain, err)
	}
	srv.galleryThumbs = pack

	// 1. Layer 2 baseline hit: w=480, w=160, and /files/pack all hit pack with ZERO network I/O.
	for _, reqPath := range []string{
		"/files/remote?url=" + url.QueryEscape("/images/individual/FA/FA-001.webp") + "&w=480",
		"/files/remote?url=" + url.QueryEscape("/images/individual/FA/FA-001.webp") + "&w=160",
		"/files/pack/images/individual/FA/FA-001.webp",
	} {
		rr := doReq(t, h, srv.Token, http.MethodGet, reqPath, nil)
		if rr.Code != 200 || rr.Header().Get("X-Handraw-Cache") != "pack" {
			t.Fatalf("%s expected 200 pack hit, got code=%d cache=%q", reqPath, rr.Code, rr.Header().Get("X-Handraw-Cache"))
		}
		if !bytes.Equal(rr.Body.Bytes(), imgA) {
			t.Fatalf("%s body mismatch", reqPath)
		}
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("baseline pack hits must make 0 upstream requests, got %d", upstreamHits.Load())
	}

	// 2. Layer 3 fallback for a brand-new official image not in the baseline pack -> persists to Layer 1.
	newReq := "/files/remote?url=" + url.QueryEscape("/images/individual/FA/FA-999.webp") + "&w=480"
	rrNew := doReq(t, h, srv.Token, http.MethodGet, newReq, nil)
	if rrNew.Code != 200 || rrNew.Header().Get("X-Handraw-Cache") != "miss" || !bytes.Equal(rrNew.Body.Bytes(), imgNew) {
		t.Fatalf("new image expected miss+upstream, got code=%d cache=%q", rrNew.Code, rrNew.Header().Get("X-Handraw-Cache"))
	}
	rrNew2 := doReq(t, h, srv.Token, http.MethodGet, newReq, nil)
	if rrNew2.Code != 200 || rrNew2.Header().Get("X-Handraw-Cache") != "hit" {
		t.Fatalf("second request for new image expected Layer 1 hit, got code=%d cache=%q", rrNew2.Code, rrNew2.Header().Get("X-Handraw-Cache"))
	}

	// 3. Layer 1 incremental override takes precedence over Layer 2 baseline pack.
	targetURL, _ := resolveRemoteMediaURL(srv, "/images/individual/FA/FA-001.webp", 480)
	writeCachedRemoteImage(remoteImgCachePath(targetURL), imgUpdated)
	rrOver := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/images/individual/FA/FA-001.webp")+"&w=480", nil)
	if rrOver.Code != 200 || rrOver.Header().Get("X-Handraw-Cache") != "hit" || !bytes.Equal(rrOver.Body.Bytes(), imgUpdated) {
		t.Fatalf("Layer 1 incremental cache must override baseline pack, got code=%d cache=%q", rrOver.Code, rrOver.Header().Get("X-Handraw-Cache"))
	}

	// 4. High-res w=960 bypasses 480px baseline pack and fetches upstream.
	rrHi := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/images/individual/FA/FA-001.webp")+"&w=960", nil)
	if rrHi.Code != 200 || !bytes.Equal(rrHi.Body.Bytes(), imgHiRes) {
		t.Fatalf("w=960 must bypass 480px baseline pack, got code=%d", rrHi.Code)
	}
}

func TestGalleryThumbsBootstrapOnceThenDeltaOnlyIncrementalSync(t *testing.T) {
	img1 := makeTaggedPNG(t, '1')
	img2v1 := makeTaggedPNG(t, '2')
	img2v2 := makeTaggedPNG(t, 'X')
	img3v2 := makeTaggedPNG(t, '3')

	zipV1, shaV1, hashesV1 := makeTestThumbsZip(t, "2026.12.05.1", map[string][]byte{
		"images/individual/FA/FA-001.webp": img1,
		"images/individual/FA/FA-002.webp": img2v1,
	})
	sum2v2 := sha256.Sum256(img2v2)
	sum3v2 := sha256.Sum256(img3v2)

	var remoteVer atomic.Int32
	remoteVer.Store(1)
	var zipDownloads atomic.Int32
	var imgDownloads atomic.Int32

	var srvURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case galleryThumbsMetaPath:
			v := remoteVer.Load()
			meta := galleryThumbsRemoteMeta{
				Version: "2026.12.05.1",
				Width:   480,
				Count:   2,
				Size:    int64(len(zipV1)),
				SHA256:  shaV1,
				URL:     srvURL + "/static/client/gallery-thumbs/gallery-thumbs-2026.12.05.1.zip",
				Files:   hashesV1,
			}
			if v == 2 {
				meta.Version = "2026.12.06.1"
				meta.Count = 3
				meta.Files = map[string]string{
					"images/individual/FA/FA-001.webp": hashesV1["images/individual/FA/FA-001.webp"], // unchanged
					"images/individual/FA/FA-002.webp": hex.EncodeToString(sum2v2[:])[:16],           // modified
					"images/individual/FA/FA-003.webp": hex.EncodeToString(sum3v2[:])[:16],           // added
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(meta)
		case "/static/client/gallery-thumbs/gallery-thumbs-2026.12.05.1.zip":
			zipDownloads.Add(1)
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipV1)
		case "/images/individual/FA/FA-002.webp":
			if gotV, wantV := r.URL.Query().Get("v"), hex.EncodeToString(sum2v2[:])[:16]; gotV != wantV {
				t.Errorf("delta fetch FA-002 missing cache-bust v=%q, got %q", wantV, gotV)
			}
			imgDownloads.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(img2v2)
		case "/images/individual/FA/FA-003.webp":
			imgDownloads.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(img3v2)
		default:
			http.NotFound(w, r)
		}
	}))
	srvURL = upstream.URL
	defer upstream.Close()

	srv, _ := setupTestServer(t, upstream.URL)
	t.Cleanup(func() {
		if srv.galleryThumbs != nil {
			_ = srv.galleryThumbs.Close()
		}
	})
	h := srv.Handler()

	// 1. Upgraded user with no local gallery-thumbs.zip bootstraps the archive ONCE.
	bootstrapped, delta := srv.syncGalleryThumbsPack(context.Background())
	if !bootstrapped || delta != 0 || zipDownloads.Load() != 1 || imgDownloads.Load() != 0 {
		t.Fatalf("expected 1-shot bootstrap, got boot=%v delta=%d zipDL=%d imgDL=%d", bootstrapped, delta, zipDownloads.Load(), imgDownloads.Load())
	}

	// 2. Subsequent startup with same version downloads NOTHING (0 zip, 0 images).
	boot2, delta2 := srv.syncGalleryThumbsPack(context.Background())
	if boot2 || delta2 != 0 || zipDownloads.Load() != 1 || imgDownloads.Load() != 0 {
		t.Fatalf("same version must download nothing, got boot=%v delta=%d zipDL=%d imgDL=%d", boot2, delta2, zipDownloads.Load(), imgDownloads.Load())
	}

	// 3. Remote publishes v2 (FA-001 unchanged, FA-002 modified, FA-003 added):
	//    Must NOT re-download zip; must fetch ONLY the 2 changed/added images incrementally!
	remoteVer.Store(2)
	boot3, delta3 := srv.syncGalleryThumbsPack(context.Background())
	if boot3 || delta3 != 2 || zipDownloads.Load() != 1 || imgDownloads.Load() != 2 {
		t.Fatalf("expected delta-only sync of 2 images with 0 zip re-download, got boot=%v delta=%d zipDL=%d imgDL=%d", boot3, delta3, zipDownloads.Load(), imgDownloads.Load())
	}

	// Verify FA-001 still serves from baseline pack, while FA-002 & FA-003 serve updated Layer 1 bytes!
	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/images/individual/FA/FA-001.webp")+"&w=480", nil)
	if rr1.Code != 200 || rr1.Header().Get("X-Handraw-Cache") != "pack" || !bytes.Equal(rr1.Body.Bytes(), img1) {
		t.Fatalf("unchanged FA-001 should serve from baseline pack, got code=%d cache=%q", rr1.Code, rr1.Header().Get("X-Handraw-Cache"))
	}
	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/images/individual/FA/FA-002.webp")+"&w=480", nil)
	if rr2.Code != 200 || rr2.Header().Get("X-Handraw-Cache") != "hit" || !bytes.Equal(rr2.Body.Bytes(), img2v2) {
		t.Fatalf("modified FA-002 should serve new Layer 1 bytes, got code=%d cache=%q", rr2.Code, rr2.Header().Get("X-Handraw-Cache"))
	}
	rr3 := doReq(t, h, srv.Token, http.MethodGet, "/files/remote?url="+url.QueryEscape("/images/individual/FA/FA-003.webp")+"&w=480", nil)
	if rr3.Code != 200 || rr3.Header().Get("X-Handraw-Cache") != "hit" || !bytes.Equal(rr3.Body.Bytes(), img3v2) {
		t.Fatalf("added FA-003 should serve new Layer 1 bytes, got code=%d cache=%q", rr3.Code, rr3.Header().Get("X-Handraw-Cache"))
	}

	// 4. Prewarmer skips URLs already covered by baseline pack or Layer 1.
	u1, _ := resolveRemoteMediaURL(srv, "/images/individual/FA/FA-001.webp", 480)
	u2, _ := resolveRemoteMediaURL(srv, "/images/individual/FA/FA-002.webp", 480)
	if warmed := srv.prewarmGalleryThumbnails(context.Background(), []string{u1, u2}, 2); warmed != 0 || imgDownloads.Load() != 2 {
		t.Fatalf("prewarm must skip pack+cache covered images, got warmed=%d imgDL=%d", warmed, imgDownloads.Load())
	}
}

func TestGalleryThumbsCandidatePriorityAndLegacyMigration(t *testing.T) {
	exeDir := filepath.Join(t.TempDir(), "bin")
	cwd := filepath.Join(t.TempDir(), "work")
	cands := galleryThumbsCandidatePaths(exeDir, cwd)
	if len(cands) < 6 {
		t.Fatalf("expected >= 6 candidate paths, got %d: %v", len(cands), cands)
	}
	wantFirst := filepath.Join(exeDir, "resources", "gallery-thumbs.pak")
	if cands[0] != wantFirst {
		t.Fatalf("expected first candidate %q, got %q", wantFirst, cands[0])
	}
	wantMac := filepath.Join(exeDir, "..", "Resources", "gallery-thumbs.pak")
	if cands[2] != wantMac {
		t.Fatalf("expected macOS Resources .pak at index 2 (%q), got %q", wantMac, cands[2])
	}
	// Legacy .zip paths must stay behind all .pak paths for seamless backward compatibility.
	lastPak, firstZip := -1, -1
	for i, c := range cands {
		if strings.HasSuffix(c, ".pak") {
			lastPak = i
		}
		if strings.HasSuffix(c, ".zip") && firstZip == -1 {
			firstZip = i
		}
	}
	if lastPak == -1 || firstZip == -1 || firstZip <= lastPak {
		t.Fatalf("all .pak paths must precede legacy .zip paths: %v", cands)
	}

	// Verify initGalleryThumbsPack migrates legacy appdir.Root()/gallery-thumbs.zip -> gallery-thumbs.pak.
	srv, _ := setupTestServer(t, "https://example.invalid")
	t.Cleanup(func() {
		if srv.galleryThumbs != nil {
			_ = srv.galleryThumbs.Close()
		}
	})
	img := makeTaggedPNG(t, 'M')
	zipBytes, _, _ := makeTestThumbsZip(t, "2026.12.20.1", map[string][]byte{
		"images/individual/FA/FA-001.webp": img,
	})
	legacyPath := filepath.Join(appdir.Root(), legacyGalleryThumbsFilename)
	if err := os.WriteFile(legacyPath, zipBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	srv.initGalleryThumbsPack()
	newPath := filepath.Join(appdir.Root(), galleryThumbsFilename)
	if !srv.galleryThumbs.Loaded() {
		t.Fatalf("expected migrated gallery-thumbs.pak to be loaded")
	}
	if data, ok := srv.galleryThumbs.Read("images/individual/FA/FA-001.webp"); !ok || !bytes.Equal(data, img) {
		t.Fatalf("expected migrated pack to serve FA-001.webp, ok=%v", ok)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("expected migrated %s to exist: %v", newPath, err)
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("expected legacy %s to be removed after verified migration, err=%v", legacyPath, err)
	}
}
