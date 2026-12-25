package server

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/netutil"
)

const (
	galleryThumbsFilename       = "gallery-thumbs.pak"
	legacyGalleryThumbsFilename = "gallery-thumbs.zip"
	galleryThumbsResourcesDir   = "resources"
	galleryThumbsMetaPath       = "/static/client/gallery-thumbs.json"
	galleryThumbsSyncKVKey      = "gallery_thumbs_sync_v1"
	maxGalleryThumbsZipBytes    = 48 << 20 // 48 MiB safety cap
)

type galleryThumbsManifest struct {
	Version     string            `json:"version"`
	GeneratedAt string            `json:"generatedAt"`
	Width       int               `json:"width"`
	Count       int               `json:"count"`
	Files       map[string]string `json:"files"`
}

type galleryThumbsRemoteMeta struct {
	Version     string            `json:"version"`
	GeneratedAt string            `json:"generatedAt"`
	Width       int               `json:"width"`
	Count       int               `json:"count"`
	Size        int64             `json:"size"`
	SHA256      string            `json:"sha256"`
	File        string            `json:"file"`
	URL         string            `json:"url"`
	Files       map[string]string `json:"files"`
}

type galleryThumbsSyncState struct {
	SyncedVersion string `json:"syncedVersion"`
	SyncedAt      string `json:"syncedAt"`
}

// galleryThumbsPack serves pre-bundled 480px WebP official gallery thumbnails
// directly from a single Store-mode ZIP file in appdir.Data() with O(1)
// in-memory path lookup and zero loose files on disk (#322).
type galleryThumbsPack struct {
	mu       sync.RWMutex
	path     string
	zr       *zip.ReadCloser
	entries  map[string]*zip.File
	lower    map[string]*zip.File
	manifest galleryThumbsManifest
}

func newGalleryThumbsPack(persistedPath string) *galleryThumbsPack {
	return &galleryThumbsPack{path: persistedPath}
}

func normalizeThumbRelPath(rel string) string {
	clean := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/"), "/")
	return clean
}

func readZipManifest(path string) (galleryThumbsManifest, int, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return galleryThumbsManifest{}, 0, err
	}
	defer zr.Close()
	var m galleryThumbsManifest
	imgCount := 0
	for _, f := range zr.File {
		name := normalizeThumbRelPath(f.Name)
		if name == "manifest.json" {
			rc, oErr := f.Open()
			if oErr == nil {
				raw, _ := io.ReadAll(io.LimitReader(rc, 4<<20))
				_ = rc.Close()
				_ = json.Unmarshal(raw, &m)
			}
			continue
		}
		if strings.HasPrefix(name, "images/") && !f.FileInfo().IsDir() {
			imgCount++
		}
	}
	if imgCount == 0 {
		return galleryThumbsManifest{}, 0, errors.New("empty gallery thumbs archive")
	}
	return m, imgCount, nil
}

// compareThumbsVersion compares dot-separated version strings (e.g. "2026.12.05.1").
func compareThumbsVersion(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(strings.TrimSpace(a), "v"), ".")
	pb := strings.Split(strings.TrimPrefix(strings.TrimSpace(b), "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var sa, sb string
		if i < len(pa) {
			sa = pa[i]
		}
		if i < len(pb) {
			sb = pb[i]
		}
		na, errA := strconv.Atoi(sa)
		nb, errB := strconv.Atoi(sb)
		if errA == nil && errB == nil {
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
			continue
		}
		if sa != sb {
			if sa < sb {
				return -1
			}
			return 1
		}
	}
	return 0
}

// SeedFrom copies a bundled installer gallery-thumbs.zip into p.path when no
// persisted pack exists yet or the bundled archive has a newer version (#322).
func (p *galleryThumbsPack) SeedFrom(bundledPath string) (bool, error) {
	if p == nil || strings.TrimSpace(p.path) == "" || strings.TrimSpace(bundledPath) == "" {
		return false, nil
	}
	if strings.EqualFold(filepath.Clean(p.path), filepath.Clean(bundledPath)) {
		return false, p.Load()
	}
	st, err := os.Stat(bundledPath)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return false, nil
	}
	bundledMeta, _, err := readZipManifest(bundledPath)
	if err != nil {
		return false, err
	}
	if curMeta, _, cErr := readZipManifest(p.path); cErr == nil {
		if bundledMeta.Version == "" || compareThumbsVersion(curMeta.Version, bundledMeta.Version) >= 0 {
			return false, p.Load()
		}
	}
	if err := os.MkdirAll(filepath.Dir(p.path), 0o755); err != nil {
		return false, err
	}
	tmpPath := p.path + ".seed.tmp"
	if err := copyThumbPackAtomic(bundledPath, tmpPath, p.path); err != nil {
		return false, err
	}
	if err := p.Load(); err != nil {
		return false, err
	}
	return true, nil
}

func copyThumbPackAtomic(src, tmpDst, finalDst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpDst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	if err := os.Rename(tmpDst, finalDst); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	return nil
}

// Load opens p.path and builds an O(1) in-memory index over its image entries.
func (p *galleryThumbsPack) Load() error {
	if p == nil || strings.TrimSpace(p.path) == "" {
		return nil
	}
	zr, err := zip.OpenReader(p.path)
	if err != nil {
		return err
	}
	entries := make(map[string]*zip.File, len(zr.File))
	lower := make(map[string]*zip.File, len(zr.File))
	var m galleryThumbsManifest
	for _, f := range zr.File {
		name := normalizeThumbRelPath(f.Name)
		if name == "manifest.json" {
			rc, oErr := f.Open()
			if oErr == nil {
				raw, _ := io.ReadAll(io.LimitReader(rc, 4<<20))
				_ = rc.Close()
				_ = json.Unmarshal(raw, &m)
			}
			continue
		}
		if !strings.HasPrefix(name, "images/") || f.FileInfo().IsDir() {
			continue
		}
		entries[name] = f
		lower[strings.ToLower(name)] = f
	}
	if len(entries) == 0 {
		_ = zr.Close()
		return errors.New("gallery thumbs archive has no images")
	}

	p.mu.Lock()
	old := p.zr
	p.zr = zr
	p.entries = entries
	p.lower = lower
	p.manifest = m
	p.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

func (p *galleryThumbsPack) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	old := p.zr
	p.zr = nil
	p.entries = nil
	p.lower = nil
	p.mu.Unlock()
	if old != nil {
		return old.Close()
	}
	return nil
}

func (p *galleryThumbsPack) Loaded() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	ok := p.zr != nil && len(p.entries) > 0
	p.mu.RUnlock()
	return ok
}

func (p *galleryThumbsPack) Version() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	v := p.manifest.Version
	p.mu.RUnlock()
	return v
}

func (p *galleryThumbsPack) FileHash(relPath string) string {
	if p == nil {
		return ""
	}
	key := normalizeThumbRelPath(relPath)
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.manifest.Files == nil {
		return ""
	}
	return p.manifest.Files[key]
}

func (p *galleryThumbsPack) Has(relPath string) bool {
	if p == nil {
		return false
	}
	key := normalizeThumbRelPath(relPath)
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.entries) == 0 {
		return false
	}
	if _, ok := p.entries[key]; ok {
		return true
	}
	_, ok := p.lower[strings.ToLower(key)]
	return ok
}

func (p *galleryThumbsPack) Read(relPath string) ([]byte, bool) {
	if p == nil {
		return nil, false
	}
	key := normalizeThumbRelPath(relPath)
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.zr == nil || len(p.entries) == 0 {
		return nil, false
	}
	f, ok := p.entries[key]
	if !ok {
		f, ok = p.lower[strings.ToLower(key)]
	}
	if !ok || f == nil {
		return nil, false
	}
	rc, err := f.Open()
	if err != nil {
		return nil, false
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxRemoteImgBytes))
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

// galleryThumbsCandidatePaths returns the ordered discovery paths for a
// pre-bundled gallery thumbnail archive, preferring resources/gallery-thumbs.pak
// so Windows users never see a confusing .zip next to handraw.exe (#904), while
// keeping backward-compatible fallback to legacy gallery-thumbs.zip.
func galleryThumbsCandidatePaths(exeDir, cwd string) []string {
	var cands []string
	if exeDir != "" {
		cands = append(cands,
			filepath.Join(exeDir, galleryThumbsResourcesDir, galleryThumbsFilename),
			filepath.Join(exeDir, galleryThumbsFilename),
			filepath.Join(exeDir, "..", "Resources", galleryThumbsFilename),
		)
	}
	if cwd != "" {
		cands = append(cands,
			filepath.Join(cwd, galleryThumbsResourcesDir, galleryThumbsFilename),
			filepath.Join(cwd, galleryThumbsFilename),
		)
	}
	if exeDir != "" {
		cands = append(cands,
			filepath.Join(exeDir, galleryThumbsResourcesDir, legacyGalleryThumbsFilename),
			filepath.Join(exeDir, legacyGalleryThumbsFilename),
			filepath.Join(exeDir, "..", "Resources", legacyGalleryThumbsFilename),
		)
	}
	if cwd != "" {
		cands = append(cands,
			filepath.Join(cwd, galleryThumbsResourcesDir, legacyGalleryThumbsFilename),
			filepath.Join(cwd, legacyGalleryThumbsFilename),
		)
	}
	return cands
}

func findBundledGalleryThumbs() string {
	var exeDir, cwd string
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	if d, err := os.Getwd(); err == nil {
		cwd = d
	}
	for _, c := range galleryThumbsCandidatePaths(exeDir, cwd) {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Size() > 0 {
			return c
		}
	}
	return ""
}

// baselinePackRelPath extracts the relative "images/..." path when targetURL
// qualifies to be served from the pre-bundled 480px baseline pack (#322, #910).
// Allows ?v= cache-buster tokens attached by /api/discover/feed so official
// catalog thumbnails hit Layer 2 directly with zero network I/O.
func baselinePackRelPath(targetURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil || !strings.HasPrefix(u.Path, "/images/") {
		return "", false
	}
	q := u.Query()
	if q.Get("original") != "" || q.Get("download") != "" {
		return "", false
	}
	if rawW := strings.TrimSpace(q.Get("w")); rawW != "" {
		if w, err := strconv.Atoi(rawW); err != nil || w > 480 {
			return "", false
		}
	}
	rel := normalizeThumbRelPath(u.Path)
	if !strings.HasPrefix(rel, "images/") || !allowedPackImageExt(rel) {
		return "", false
	}
	return rel, true
}

// packFallbackRelPath resolves any /images/* catalog path (regardless of ?v= or ?w=)
// so serveCachedRemoteURL can degrade gracefully to local gallery-thumbs.pak when
// upstream returns 429/502/503/timeout or the host circuit breaker is open (#910).
func packFallbackRelPath(targetURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil || !strings.HasPrefix(u.Path, "/images/") {
		return "", false
	}
	if u.Query().Get("download") != "" {
		return "", false
	}
	rel := normalizeThumbRelPath(u.Path)
	if !strings.HasPrefix(rel, "images/") || !allowedPackImageExt(rel) {
		return "", false
	}
	return rel, true
}

func (s *Server) serveGalleryPackFallback(w http.ResponseWriter, targetURL, cacheHeader, cacheControl string) bool {
	if s == nil || s.galleryThumbs == nil {
		return false
	}
	rel, ok := packFallbackRelPath(targetURL)
	if !ok {
		return false
	}
	data, found := s.galleryThumbs.Read(rel)
	if !found || len(data) == 0 {
		return false
	}
	w.Header().Set("Content-Type", detectRemoteImageMIME(data))
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("X-Handraw-Cache", cacheHeader)
	_, _ = w.Write(data)
	return true
}

// initGalleryThumbsPack seeds appdir.Root()/gallery-thumbs.pak from any
// bundled installer copy (or migrates a legacy gallery-thumbs.zip in place)
// and opens the persisted archive in memory (#322, #904).
func (s *Server) initGalleryThumbsPack() {
	if s == nil {
		return
	}
	root := appdir.Root()
	if s.galleryThumbs == nil {
		s.galleryThumbs = newGalleryThumbsPack(filepath.Join(root, galleryThumbsFilename))
	}
	if bundled := findBundledGalleryThumbs(); bundled != "" {
		_, _ = s.galleryThumbs.SeedFrom(bundled)
	}
	// Migrate legacy appdir.Root()/gallery-thumbs.zip seamlessly so upgraded
	// users never re-download the baseline archive (#904).
	legacyPath := filepath.Join(root, legacyGalleryThumbsFilename)
	if !strings.EqualFold(filepath.Clean(s.galleryThumbs.path), filepath.Clean(legacyPath)) {
		if st, err := os.Stat(legacyPath); err == nil && !st.IsDir() && st.Size() > 0 {
			migrated, mErr := s.galleryThumbs.SeedFrom(legacyPath)
			if mErr == nil && s.galleryThumbs.Loaded() {
				if migrated || s.galleryThumbs.path != legacyPath {
					_ = os.Remove(legacyPath)
				}
			}
		}
	}
	if !s.galleryThumbs.Loaded() {
		_ = s.galleryThumbs.Load()
	}
}

// syncGalleryThumbsPack handles both:
//  1. One-shot bootstrap for existing upgraded users who have no local
//     gallery-thumbs.zip yet (downloads the single verified archive once).
//  2. Incremental delta sync when gallery-thumbs.zip already exists locally:
//     NEVER re-downloads the full archive; only fetches changed/added image
//     paths into Layer 1 remote-img/ cache (#322).
func (s *Server) syncGalleryThumbsPack(ctx context.Context) (bootstrapped bool, deltaWarmed int) {
	if s == nil || s.Site == nil {
		return false, 0
	}
	if s.galleryThumbs == nil {
		s.galleryThumbs = newGalleryThumbsPack(filepath.Join(appdir.Root(), galleryThumbsFilename))
		_ = s.galleryThumbs.Load()
	}

	metaURL := s.Site.Base() + galleryThumbsMetaPath
	mCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	meta, err := fetchGalleryThumbsMeta(mCtx, metaURL)
	cancel()
	if err != nil || strings.TrimSpace(meta.Version) == "" {
		return false, 0
	}

	// Case 1: Existing user upgraded via bare binary and has no baseline archive yet.
	// Download the single verified baseline archive ONCE, then never again on app updates.
	if !s.galleryThumbs.Loaded() && strings.TrimSpace(meta.URL) != "" && strings.TrimSpace(meta.SHA256) != "" {
		dlURL := strings.TrimSpace(meta.URL)
		if strings.HasPrefix(dlURL, "/") {
			dlURL = s.Site.Base() + dlURL
		}
		if u, uErr := url.Parse(dlURL); uErr == nil && s.allowedRemoteImageHost(u.Hostname()) {
			dCtx, dCancel := context.WithTimeout(ctx, 90*time.Second)
			dErr := s.downloadVerifiedThumbsPack(dCtx, dlURL, meta.SHA256)
			dCancel()
			if dErr == nil {
				if lErr := s.galleryThumbs.Load(); lErr == nil {
					s.saveGalleryThumbsSyncState(meta.Version)
					return true, 0
				}
			}
		}
		return false, 0
	}

	// Case 2: Baseline pack already exists on disk. Never re-download the full zip;
	// diff remote meta.Files against local baseline hashes and incrementally fetch
	// ONLY added or modified thumbnails into Layer 1 remote-img/ cache.
	if !s.galleryThumbs.Loaded() {
		return false, 0
	}
	var synced galleryThumbsSyncState
	if s.DB != nil {
		_ = s.DB.GetKV(galleryThumbsSyncKVKey, &synced)
	}
	localVer := s.galleryThumbs.Version()
	if compareThumbsVersion(localVer, meta.Version) >= 0 || compareThumbsVersion(synced.SyncedVersion, meta.Version) >= 0 {
		return false, 0
	}

	var deltaJobs []thumbWarmJob
	for rel, remoteHash := range meta.Files {
		norm := normalizeThumbRelPath(rel)
		if !strings.HasPrefix(norm, "images/") || !allowedPackImageExt(norm) {
			continue
		}
		if localHash := s.galleryThumbs.FileHash(norm); localHash != "" && strings.EqualFold(localHash, remoteHash) {
			continue
		}
		cacheURL, rErr := resolveRemoteMediaURL(s, "/"+norm, 480)
		if rErr != nil {
			continue
		}
		fetchURL := cacheURL
		if h := strings.TrimSpace(remoteHash); h != "" {
			if u, uErr := url.Parse(cacheURL); uErr == nil {
				q := u.Query()
				q.Set("v", h)
				u.RawQuery = q.Encode()
				fetchURL = u.String()
			}
		}
		deltaJobs = append(deltaJobs, thumbWarmJob{fetchURL: fetchURL, cacheURL: cacheURL})
	}
	if len(deltaJobs) == 0 {
		s.saveGalleryThumbsSyncState(meta.Version)
		return false, 0
	}
	warmed := s.prewarmGalleryThumbnailsJobs(ctx, deltaJobs, 2, true)
	if warmed == len(deltaJobs) {
		s.saveGalleryThumbsSyncState(meta.Version)
	}
	return false, warmed
}

func (s *Server) saveGalleryThumbsSyncState(version string) {
	if s == nil || s.DB == nil || strings.TrimSpace(version) == "" {
		return
	}
	_ = s.DB.SetKV(galleryThumbsSyncKVKey, galleryThumbsSyncState{
		SyncedVersion: strings.TrimSpace(version),
		SyncedAt:      time.Now().UTC().Format(time.RFC3339),
	})
}

func fetchGalleryThumbsMeta(ctx context.Context, metaURL string) (galleryThumbsRemoteMeta, error) {
	var meta galleryThumbsRemoteMeta
	hc := netutil.NewClient(15 * time.Second)
	resp, err := netutil.DoWithRetry(ctx, hc, func() (*http.Request, error) {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, metaURL, nil)
		if rErr != nil {
			return nil, rErr
		}
		req.Header.Set("User-Agent", "handraw-client")
		return req, nil
	})
	if err != nil {
		return meta, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return meta, fmt.Errorf("gallery-thumbs meta HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return meta, err
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return meta, err
	}
	return meta, nil
}

func (s *Server) downloadVerifiedThumbsPack(ctx context.Context, dlURL, wantSHA256 string) error {
	if err := os.MkdirAll(filepath.Dir(s.galleryThumbs.path), 0o755); err != nil {
		return err
	}
	hc := &http.Client{Timeout: 90 * time.Second, Transport: netutil.NewTransport()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "handraw-client/"+s.Version)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download gallery-thumbs HTTP %d", resp.StatusCode)
	}

	tmpPath := s.galleryThumbs.path + ".dl.tmp"
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, h), io.LimitReader(resp.Body, maxGalleryThumbsZipBytes+1))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil || n == 0 || n > maxGalleryThumbsZipBytes {
		_ = os.Remove(tmpPath)
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		return errors.New("invalid gallery-thumbs archive size")
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotSHA, strings.TrimSpace(wantSHA256)) {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("gallery-thumbs sha256 mismatch: got %s want %s", gotSHA, wantSHA256)
	}
	if _, _, vErr := readZipManifest(tmpPath); vErr != nil {
		_ = os.Remove(tmpPath)
		return vErr
	}
	// Close any existing handle before replacing (important on Windows).
	_ = s.galleryThumbs.Close()
	if err := os.Rename(tmpPath, s.galleryThumbs.path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
