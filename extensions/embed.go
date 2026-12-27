package extensions

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed all:handraw-clipper
var ClipperFS embed.FS

//go:embed all:handraw-publisher
var PublisherFS embed.FS

type extCacheKey struct {
	kind   string
	absDir string
}

type extCacheEntry struct {
	contentHash  string
	defaultsHash string
}

var (
	extCacheMu        sync.Mutex
	extCache          = map[extCacheKey]extCacheEntry{}
	extDirLocksMu     sync.Mutex
	extDirLocks       = map[extCacheKey]*sync.Mutex{}
	clipperHashOnce   sync.Once
	clipperHashVal    string
	clipperVerOnce    sync.Once
	clipperVerVal     string
	publisherHashOnce sync.Once
	publisherHashVal  string
	publisherVerOnce  sync.Once
	publisherVerVal   string
)

func readEmbeddedManifestVersion(fsys embed.FS, manifestPath string) string {
	data, err := fsys.ReadFile(manifestPath)
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &m) != nil {
		return ""
	}
	return strings.TrimSpace(m.Version)
}

// ClipperVersion returns the version string from the embedded handraw-clipper manifest.json.
func ClipperVersion() string {
	clipperVerOnce.Do(func() {
		clipperVerVal = readEmbeddedManifestVersion(ClipperFS, "handraw-clipper/manifest.json")
	})
	return clipperVerVal
}

// PublisherVersion returns the version string from the embedded handraw-publisher manifest.json.
func PublisherVersion() string {
	publisherVerOnce.Do(func() {
		publisherVerVal = readEmbeddedManifestVersion(PublisherFS, "handraw-publisher/manifest.json")
	})
	return publisherVerVal
}

func lockExtDir(kind, absDir string) func() {
	key := extCacheKey{kind: kind, absDir: absDir}
	extDirLocksMu.Lock()
	mu := extDirLocks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		extDirLocks[key] = mu
	}
	extDirLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func computeEmbeddedHash(fsys embed.FS, rootName string) string {
	h := sha256.New()
	_ = fs.WalkDir(fsys, rootName, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(path, rootName), "/")
		if rel == "" || strings.EqualFold(filepath.Base(rel), "defaults.json") {
			return nil
		}
		_, _ = h.Write([]byte(rel))
		if d.IsDir() {
			_, _ = h.Write([]byte("/\n"))
			return nil
		}
		_, _ = h.Write([]byte(":"))
		if data, err := fsys.ReadFile(path); err == nil {
			_, _ = h.Write(data)
		}
		_, _ = h.Write([]byte("\n"))
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

func clipperContentHash() string {
	clipperHashOnce.Do(func() {
		clipperHashVal = computeEmbeddedHash(ClipperFS, "handraw-clipper")
	})
	return clipperHashVal
}

func publisherContentHash() string {
	publisherHashOnce.Do(func() {
		publisherHashVal = computeEmbeddedHash(PublisherFS, "handraw-publisher")
	})
	return publisherHashVal
}

func hashDefaultsFields(clientURL, token, siteBase string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(clientURL))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(token))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(siteBase))
	return hex.EncodeToString(h.Sum(nil))
}

func normalizeExtCacheDir(dstDir string) string {
	dstDir = strings.TrimSpace(dstDir)
	if dstDir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dstDir); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(dstDir)
}

func extCacheHit(kind, absDir, contentHash, defaultsHash string) bool {
	if absDir == "" {
		return false
	}
	extCacheMu.Lock()
	ent, ok := extCache[extCacheKey{kind: kind, absDir: absDir}]
	extCacheMu.Unlock()
	if !ok || ent.contentHash != contentHash || ent.defaultsHash != defaultsHash {
		return false
	}
	if st, err := os.Stat(filepath.Join(absDir, "manifest.json")); err != nil || st.IsDir() {
		return false
	}
	st, err := os.Stat(filepath.Join(absDir, "defaults.json"))
	return err == nil && !st.IsDir()
}

func setExtCache(kind, absDir, contentHash, defaultsHash string) {
	if absDir == "" {
		return
	}
	extCacheMu.Lock()
	extCache[extCacheKey{kind: kind, absDir: absDir}] = extCacheEntry{
		contentHash:  contentHash,
		defaultsHash: defaultsHash,
	}
	extCacheMu.Unlock()
}

func invalidateExtCache(kind, dstDir string) {
	absDir := normalizeExtCacheDir(dstDir)
	if absDir == "" {
		return
	}
	extCacheMu.Lock()
	delete(extCache, extCacheKey{kind: kind, absDir: absDir})
	extCacheMu.Unlock()
}

// normalizeClipperDefaults normalizes empty URLs/whitespace consistently for hashing and writes.
func normalizeClipperDefaults(defs ClipperDefaults) ClipperDefaults {
	defs.ClientURL = strings.TrimRight(strings.TrimSpace(defs.ClientURL), "/")
	if defs.ClientURL == "" {
		defs.ClientURL = "http://127.0.0.1:18520"
	}
	defs.ClipToken = strings.TrimSpace(defs.ClipToken)
	defs.SiteBase = strings.TrimRight(strings.TrimSpace(defs.SiteBase), "/")
	if defs.SiteBase == "" {
		defs.SiteBase = "https://handraw-style.com"
	}
	return defs
}

// normalizePublisherDefaults normalizes empty URLs/whitespace consistently for hashing and writes.
func normalizePublisherDefaults(defs PublisherDefaults) PublisherDefaults {
	defs.ClientURL = strings.TrimRight(strings.TrimSpace(defs.ClientURL), "/")
	if defs.ClientURL == "" {
		defs.ClientURL = "http://127.0.0.1:18520"
	}
	defs.PublishToken = strings.TrimSpace(defs.PublishToken)
	defs.SiteBase = strings.TrimRight(strings.TrimSpace(defs.SiteBase), "/")
	if defs.SiteBase == "" {
		defs.SiteBase = "https://handraw-style.com"
	}
	return defs
}

// ClipperDefaults is written into the extracted extension folder as defaults.json
// so single-binary installs work immediately after loading in Chrome/Edge without
// manually copying and pasting the pairing token (#185).
type ClipperDefaults struct {
	ClientURL string `json:"clientUrl"`
	ClipToken string `json:"clipToken"`
	SiteBase  string `json:"siteBase,omitempty"`
	PairedAt  string `json:"pairedAt,omitempty"`
}

// PublisherDefaults is written into the extracted handraw-publisher extension
// folder as defaults.json so Chrome/Edge auto-pairs with the local desktop client (#279).
type PublisherDefaults struct {
	ClientURL    string `json:"clientUrl"`
	PublishToken string `json:"publishToken"`
	SiteBase     string `json:"siteBase,omitempty"`
	PairedAt     string `json:"pairedAt,omitempty"`
}

func extractEmbeddedExtension(fsys embed.FS, rootName, dstDir string) error {
	dstDir = strings.TrimSpace(dstDir)
	if dstDir == "" {
		return errors.New("empty extension destination directory")
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	return fs.WalkDir(fsys, rootName, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel := strings.TrimPrefix(path, rootName)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			return nil
		}
		// Never copy any stray defaults.json from embedded assets; always generate fresh below.
		if strings.EqualFold(filepath.Base(rel), "defaults.json") {
			return nil
		}
		dst := filepath.Join(dstDir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := fsys.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if cur, rErr := os.ReadFile(dst); rErr == nil && bytes.Equal(cur, data) {
			return nil
		}
		return writeAtomic(dst, data, 0o644)
	})
}

// EnsureClipper materializes the embedded handraw-clipper Chrome/Edge extension
// into dstDir (updating any changed extension files) and writes pre-paired
// defaults.json with mode 0600 (#185). Repeated calls with unchanged embedded
// assets and defaults hit an in-memory cache verified by a single stat of
// manifest.json (#949).
func EnsureClipper(dstDir string, defs ClipperDefaults) error {
	dstDir = strings.TrimSpace(dstDir)
	if dstDir == "" {
		return errors.New("empty extension destination directory")
	}
	defs = normalizeClipperDefaults(defs)
	absDir := normalizeExtCacheDir(dstDir)
	unlock := lockExtDir("clipper", absDir)
	defer unlock()
	cHash := clipperContentHash()
	dHash := hashDefaultsFields(defs.ClientURL, defs.ClipToken, defs.SiteBase)
	if extCacheHit("clipper", absDir, cHash, dHash) {
		return nil
	}
	if err := extractEmbeddedExtension(ClipperFS, "handraw-clipper", dstDir); err != nil {
		return err
	}
	if err := writeClipperDefaultsFile(dstDir, defs); err != nil {
		return err
	}
	setExtCache("clipper", absDir, cHash, dHash)
	return nil
}

// EnsurePublisher materializes the embedded handraw-publisher Chrome/Edge
// extension into dstDir and writes pre-paired defaults.json with mode 0600 (#279).
// Repeated calls with unchanged embedded assets and defaults hit an in-memory
// cache verified by statting manifest.json and defaults.json (#949).
func EnsurePublisher(dstDir string, defs PublisherDefaults) error {
	dstDir = strings.TrimSpace(dstDir)
	if dstDir == "" {
		return errors.New("empty extension destination directory")
	}
	defs = normalizePublisherDefaults(defs)
	absDir := normalizeExtCacheDir(dstDir)
	unlock := lockExtDir("publisher", absDir)
	defer unlock()
	cHash := publisherContentHash()
	dHash := hashDefaultsFields(defs.ClientURL, defs.PublishToken, defs.SiteBase)
	if extCacheHit("publisher", absDir, cHash, dHash) {
		return nil
	}
	if err := extractEmbeddedExtension(PublisherFS, "handraw-publisher", dstDir); err != nil {
		return err
	}
	if err := writePublisherDefaultsFile(dstDir, defs); err != nil {
		return err
	}
	setExtCache("publisher", absDir, cHash, dHash)
	return nil
}

// WritePublisherDefaults writes or updates defaults.json in dstDir with 0600 permissions.
func WritePublisherDefaults(dstDir string, defs PublisherDefaults) error {
	dstDir = strings.TrimSpace(dstDir)
	if dstDir == "" {
		return errors.New("empty publisher directory")
	}
	defs = normalizePublisherDefaults(defs)
	absDir := normalizeExtCacheDir(dstDir)
	unlock := lockExtDir("publisher", absDir)
	defer unlock()
	if err := writePublisherDefaultsFile(dstDir, defs); err != nil {
		return err
	}
	invalidateExtCache("publisher", dstDir)
	return nil
}

func writePublisherDefaultsFile(dstDir string, defs PublisherDefaults) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	target := filepath.Join(dstDir, "defaults.json")
	if raw, err := os.ReadFile(target); err == nil {
		var prev PublisherDefaults
		if json.Unmarshal(raw, &prev) == nil &&
			prev.ClientURL == defs.ClientURL &&
			prev.PublishToken == defs.PublishToken &&
			prev.SiteBase == defs.SiteBase &&
			prev.PairedAt != "" {
			return nil
		}
	}
	if defs.PairedAt == "" {
		defs.PairedAt = time.Now().UTC().Format(time.RFC3339)
	}
	b, err := json.MarshalIndent(defs, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(target, append(b, '\n'), 0o600)
}

// WriteClipperDefaults writes or updates defaults.json in dstDir with 0600 permissions.
func WriteClipperDefaults(dstDir string, defs ClipperDefaults) error {
	dstDir = strings.TrimSpace(dstDir)
	if dstDir == "" {
		return errors.New("empty clipper directory")
	}
	defs = normalizeClipperDefaults(defs)
	absDir := normalizeExtCacheDir(dstDir)
	unlock := lockExtDir("clipper", absDir)
	defer unlock()
	if err := writeClipperDefaultsFile(dstDir, defs); err != nil {
		return err
	}
	invalidateExtCache("clipper", dstDir)
	return nil
}

func writeClipperDefaultsFile(dstDir string, defs ClipperDefaults) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	target := filepath.Join(dstDir, "defaults.json")
	// Preserve PairedAt if the effective fields have not changed so we avoid churning disk.
	if raw, err := os.ReadFile(target); err == nil {
		var prev ClipperDefaults
		if json.Unmarshal(raw, &prev) == nil &&
			prev.ClientURL == defs.ClientURL &&
			prev.ClipToken == defs.ClipToken &&
			prev.SiteBase == defs.SiteBase &&
			prev.PairedAt != "" {
			return nil
		}
	}
	if defs.PairedAt == "" {
		defs.PairedAt = time.Now().UTC().Format(time.RFC3339)
	}
	b, err := json.MarshalIndent(defs, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(target, append(b, '\n'), 0o600)
}

func writeAtomic(dst string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dst)
	f, err := os.CreateTemp(dir, "."+filepath.Base(dst)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return os.WriteFile(dst, data, perm)
	}
	cleanup = false
	return nil
}
