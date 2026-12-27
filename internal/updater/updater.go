// Package updater checks official mirror / AtomGit / GitHub Releases for new
// versions, verifies the ed25519-signed SHA256SUMS (like Magpie), replaces the
// program, and updates the resource pack file by file.
package updater

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/netutil"
)

// PublicKey verifies release signatures. Set at build time with
// -ldflags "-X github.com/yang0/handraw-client/internal/updater.PublicKey=<base64>".
var PublicKey = ""

const Repo = "yang0/handraw-client"

const (
	maxMetadataBytes     = 4 << 20   // 4 MiB for SHA256SUMS / manifest.json
	maxSigBytes          = 16 << 10  // 16 KiB for ed25519 signature files
	maxBinaryBytes       = 256 << 20 // 256 MiB max installer download
	maxResourceFileBytes = 64 << 20  // 64 MiB max single resource pack file
	maxUnzipTotalBytes   = 512 << 20 // 512 MiB max total extracted bundle size
	maxUnzipFileBytes    = 256 << 20 // 256 MiB max single extracted file
	maxUnzipFiles        = 2000      // max archive entries in macOS bundle zip
)

// Feeds are tried in order; the first that answers wins.
// Metadata checks (< 2 KB) prefer the Cloudflare-cached static latest.json
// with ETag/304 so large user bases put near-zero load on origin or AtomGit API;
// 26 MB binary downloads prefer asset.Mirrors (AtomGit Releases CDN first) (#182).
var Feeds = []string{
	"https://handraw-style.com/static/client/latest.json",
	"https://api.atomgit.com/api/v5/repos/yang0/handraw-client/releases/latest",
	"https://api.github.com/repos/" + Repo + "/releases/latest",
}

type Asset struct {
	Name    string   `json:"name"`
	URL     string   `json:"browser_download_url"`
	Mirrors []string `json:"mirrors,omitempty"`
	Size    int64    `json:"size"`
}

type Release struct {
	Tag            string   `json:"tag_name"`
	Name           string   `json:"name"`
	Body           string   `json:"body"`
	Published      string   `json:"published_at"`
	CreatedAt      string   `json:"created_at,omitempty"`
	Assets         []Asset  `json:"assets"`
	Feed           string   `json:"feed"`
	RolloutPercent int      `json:"rolloutPercent,omitempty"`
	SpreadHours    *float64 `json:"spreadHours,omitempty"`
}

type Status struct {
	Current           string `json:"current"`
	Latest            string `json:"latest"`
	Notes             string `json:"notes"`
	Available         bool   `json:"available"`
	Checking          bool   `json:"checking"`
	Downloading       bool   `json:"downloading"`
	Progress          int    `json:"progress"`
	DownloadedBytes   int64  `json:"downloadedBytes,omitempty"`
	TotalBytes        int64  `json:"totalBytes,omitempty"`
	Ready             bool   `json:"ready"` // downloaded and verified; restart or quit to apply
	Error             string `json:"error,omitempty"`
	CheckedAt         string `json:"checkedAt,omitempty"`
	AssetName         string `json:"assetName,omitempty"`
	AutoMode          string `json:"autoMode,omitempty"`          // auto | notify | off
	AutoApplyOnQuit   bool   `json:"autoApplyOnQuit,omitempty"`   // will silently replace on normal exit
	StagedVersion     string `json:"stagedVersion,omitempty"`     // verified version ready on disk
	AutoDeferredUntil string `json:"autoDeferredUntil,omitempty"` // spread-window scheduled download time
	ApplyFailed       bool   `json:"applyFailed,omitempty"`       // previous quit-apply failed (stop loop)
	ResourceLocal     string `json:"resourceLocal,omitempty"`
	ResourceNew       string `json:"resourceNew,omitempty"`
	ResourceFiles     int    `json:"resourceFiles,omitempty"`
	ResourceBytes     int64  `json:"resourceBytes,omitempty"`
}

type Updater struct {
	Version              string
	Dir                  string // where downloads are staged
	HTTP                 *http.Client
	DownloadStallTimeout time.Duration
	CheckCooldown        time.Duration
	StartupDelayMin      time.Duration
	StartupDelayMax      time.Duration
	Mode                 func() string    // returns auto | notify | off
	IsBusy               func() bool      // true when active generation jobs should defer download/apply
	BucketKey            func() string    // stable anonymous device ID for rollout bucketing
	Now                  func() time.Time // overridable clock for tests
	mu                   sync.Mutex
	applyMu              sync.Mutex
	stateMu              sync.Mutex
	status               Status
	release              *Release
	staged               string
	stagedVersion        string
	stagedSHA256         string
	applied              bool
	appliedExe           string
	executableFn         func() (string, error) // overridable in tests
	nudgeCh              chan struct{}
	OnChange             func(Status)
	OnDownloadError      func(version string, err error)
}

func New(version, dir string) *Updater {
	u := &Updater{
		Version: version,
		Dir:     dir,
		HTTP:    netutil.NewClient(30 * time.Minute),
		status:  Status{Current: version, AutoMode: AutoModeAuto},
		nudgeCh: make(chan struct{}, 1),
	}
	u.LoadStaged()
	return u
}

func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

func (u *Updater) set(fn func(*Status)) {
	u.mu.Lock()
	fn(&u.status)
	s := u.status
	u.mu.Unlock()
	if u.OnChange != nil {
		u.OnChange(s)
	}
}

// Loop checks now and every interval until ctx ends.
func (u *Updater) Loop(ctx context.Context, interval time.Duration, enabled func() bool) {
	t := time.NewTimer(5 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if enabled() {
				_, _ = u.Check(ctx)
			}
			t.Reset(interval)
		}
	}
}

// Check reads the latest release from the first reachable feed, honoring ETag/304.
func (u *Updater) Check(ctx context.Context) (Status, error) {
	u.set(func(s *Status) { s.Checking = true; s.Error = "" })
	u.stateMu.Lock()
	ps := u.loadState()
	u.stateMu.Unlock()

	var lastErr error
	for _, feed := range Feeds {
		var ifNoneMatch string
		var cached *Release
		if ps.ETagFeed == feed && ps.ETag != "" && ps.CachedRelease != nil {
			ifNoneMatch = ps.ETag
			cached = ps.CachedRelease
		}
		rel, etag, notModified, err := u.fetchRelease(ctx, feed, ifNoneMatch, cached)
		if err != nil {
			lastErr = err
			continue
		}
		checkedAt := u.now()
		u.updateState(func(s *persistedState) {
			s.LastCheckAt = checkedAt.UTC().Format(time.RFC3339)
			prevCached := s.CachedRelease
			prevETag := s.ETag
			prevETagFeed := s.ETagFeed
			s.CachedRelease = rel
			if notModified {
				return
			}
			if etag != "" {
				s.ETag = etag
				s.ETagFeed = feed
			} else if s.ETagFeed == feed {
				s.ETag = ""
				s.ETagFeed = ""
			}
			// If the upstream manifest changed (new ETag or changed integrity/asset
			// mirror metadata) for the currently failed version, immediately clear
			// auto-download failure lockout/backoff so a mirror hotfix recovers
			// devices without waiting 24h (#906).
			latestVer := strings.TrimPrefix(strings.TrimSpace(rel.Tag), "v")
			if s.AutoFailVersion != "" && s.AutoFailVersion == latestVer &&
				releaseMetadataChanged(prevETagFeed, prevETag, feed, etag, prevCached, rel) {
				s.AutoFailVersion = ""
				s.AutoFailCount = 0
				s.AutoFailAt = ""
				s.NextRetryAt = ""
			}
		})
		return u.applyReleaseStatus(rel, checkedAt), nil
	}
	msg := "检查更新失败"
	if lastErr != nil {
		msg += "：" + lastErr.Error()
	}
	u.set(func(s *Status) {
		s.Checking = false
		s.Error = msg
		s.CheckedAt = u.now().Format(time.RFC3339)
		s.AutoMode = u.currentMode()
	})
	return u.Status(), lastErr
}

func (u *Updater) applyReleaseStatus(rel *Release, checkedAt time.Time) Status {
	latest := strings.TrimPrefix(rel.Tag, "v")
	asset := selectReleaseAsset(rel, runtime.GOOS, runtime.GOARCH)
	// A release may ship some platforms first (e.g. Windows before macOS),
	// or the current OS may not publish prebuilt binaries (e.g. Linux nogui).
	// Only offer it when this platform has an asset and signed checksums (#180, #322).
	avail := asset != "" && Newer(latest, u.Version) && releaseHas(rel, asset, "SHA256SUMS", "SHA256SUMS.sig")
	mode := u.currentMode()
	u.mu.Lock()
	u.release = rel
	sameStaged := u.staged != "" && u.stagedVersion == latest && u.status.Ready
	u.mu.Unlock()
	u.set(func(s *Status) {
		s.Checking = false
		s.Latest = latest
		s.Notes = rel.Body
		s.Available = avail
		s.CheckedAt = checkedAt.Format(time.RFC3339)
		s.AssetName = asset
		s.AutoMode = mode
		if !avail {
			s.Ready = false
			s.AutoApplyOnQuit = false
			s.AutoDeferredUntil = ""
		} else if sameStaged {
			s.Ready = true
			s.Progress = 100
			s.StagedVersion = latest
			s.AutoApplyOnQuit = mode == AutoModeAuto && !s.ApplyFailed
		} else if s.Ready && s.StagedVersion != latest {
			// A newer version superseded an older staged build.
			s.Ready = false
			s.Progress = 0
			s.AutoApplyOnQuit = false
		}
	})
	return u.Status()
}

func (u *Updater) fetchRelease(ctx context.Context, feed, ifNoneMatch string, cached *Release) (*Release, string, bool, error) {
	c := netutil.NewClient(20 * time.Second)
	resp, err := netutil.DoWithRetry(ctx, c, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", feed, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json, application/json;q=0.9")
		req.Header.Set("User-Agent", "handraw-client/"+u.Version)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		return req, nil
	})
	if err != nil {
		return nil, "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && cached != nil {
		cp := *cached
		cp.Feed = feed
		return &cp, ifNoneMatch, true, nil
	}
	if resp.StatusCode != 200 {
		return nil, "", false, fmt.Errorf("%s 返回 %d", hostOf(feed), resp.StatusCode)
	}
	var rel Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return nil, "", false, err
	}
	if rel.Tag == "" {
		return nil, "", false, errors.New("发布信息缺少版本号")
	}
	if strings.TrimSpace(rel.Published) == "" && strings.TrimSpace(rel.CreatedAt) != "" {
		rel.Published = strings.TrimSpace(rel.CreatedAt)
	}
	rel.Feed = feed
	return &rel, strings.TrimSpace(resp.Header.Get("ETag")), false, nil
}

func hostOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	if i := strings.IndexByte(u, '/'); i > 0 {
		return u[:i]
	}
	return u
}

// releaseHas reports whether every named asset is attached to rel.
func releaseHas(rel *Release, names ...string) bool {
	have := map[string]bool{}
	for _, a := range rel.Assets {
		have[a.Name] = true
	}
	for _, n := range names {
		if !have[n] {
			return false
		}
	}
	return true
}

// assetName is the program file for this platform, e.g. handraw-windows-amd64.exe.
// Returns "" on platforms that do not ship prebuilt release binaries (e.g. Linux nogui) (#180).
func assetName() string { return assetNameFor(runtime.GOOS, runtime.GOARCH) }

func assetNameFor(goos, goarch string) string {
	switch goos {
	case "windows":
		return "handraw-windows-" + goarch + ".exe"
	case "darwin":
		return "handraw-darwin-" + goarch + ".zip"
	default:
		return ""
	}
}

// updateAssetNamesFor lists preferred in-app auto-updater assets in priority
// order. On macOS we prefer the slim "-update.zip" (without gallery-thumbs.zip)
// so app upgrades never re-download bundled gallery thumbnails, falling back to
// the full ".zip" on older releases (#322).
func updateAssetNamesFor(goos, goarch string) []string {
	switch goos {
	case "windows":
		return []string{"handraw-windows-" + goarch + ".exe"}
	case "darwin":
		return []string{"handraw-darwin-" + goarch + "-update.zip", "handraw-darwin-" + goarch + ".zip"}
	default:
		return nil
	}
}

func isValidUpdateAssetFor(name, goos, goarch string) bool {
	if name == "" {
		return false
	}
	for _, cand := range updateAssetNamesFor(goos, goarch) {
		if cand == name {
			return true
		}
	}
	return false
}

func selectReleaseAsset(rel *Release, goos, goarch string) string {
	cands := updateAssetNamesFor(goos, goarch)
	if len(cands) == 0 {
		return ""
	}
	if rel != nil {
		for _, cand := range cands {
			for _, a := range rel.Assets {
				if a.Name == cand {
					return cand
				}
			}
		}
	}
	return assetNameFor(goos, goarch)
}

// Newer reports whether SemVer a is newer than b ("dev" is treated as oldest).
// Prerelease suffixes follow SemVer 2.0 precedence: 1.0.0 > 1.0.0-rc.1 > 1.0.0-beta.2 > 1.0.0-beta.1.
func Newer(a, b string) bool {
	if a == "" {
		return false
	}
	if b == "" || b == "dev" {
		return a != "dev"
	}
	if a == "dev" {
		return false
	}
	pa, preA := parseSemver(a)
	pb, preB := parseSemver(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x > y
		}
	}
	if preA == preB {
		return false
	}
	if preA == "" {
		return true // release beats prerelease of the same core version
	}
	if preB == "" {
		return false // prerelease never beats its own release
	}
	return comparePrerelease(preA, preB) > 0
}

func parseSemver(v string) ([]int, string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	pre := ""
	if i := strings.IndexByte(v, '-'); i >= 0 {
		pre = v[i+1:]
		v = v[:i]
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out, pre
}

func comparePrerelease(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, errA := strconv.Atoi(pa[i])
		nb, errB := strconv.Atoi(pb[i])
		switch {
		case errA == nil && errB == nil:
			if na < nb {
				return -1
			}
			return 1
		case errA == nil:
			return -1 // SemVer 2.0: numeric identifiers have lower precedence than non-numeric
		case errB == nil:
			return 1
		case pa[i] < pb[i]:
			return -1
		default:
			return 1
		}
	}
	if len(pa) < len(pb) {
		return -1
	}
	if len(pa) > len(pb) {
		return 1
	}
	return 0
}

func (u *Updater) asset(name string) (Asset, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.release == nil {
		return Asset{}, false
	}
	for _, a := range u.release.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// VerifySums checks the ed25519 signature over "handraw release <version>\n" + SHA256SUMS
// and returns the file -> hash map.
func VerifySums(version string, sums, sigB64 []byte, pubB64 string) (map[string]string, error) {
	if pubB64 == "" {
		return nil, errors.New("此版本未内置更新公钥，不能自动更新")
	}
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubB64))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("更新公钥无效")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigB64)))
	if err != nil {
		return nil, errors.New("签名格式无效")
	}
	msg := append([]byte("handraw release "+strings.TrimPrefix(version, "v")+"\n"), sums...)
	if !ed25519.Verify(ed25519.PublicKey(pub), msg, sig) {
		return nil, errors.New("签名校验失败，已拒绝此更新")
	}
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 {
			out[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	return out, nil
}

// Download fetches, verifies and stages the new program.
// Prefers asset.Mirrors (e.g. AtomGit Releases CDN) before asset.URL (#182).
func (u *Updater) Download(ctx context.Context) error {
	u.mu.Lock()
	st := u.status
	if st.Downloading {
		u.mu.Unlock()
		return nil
	}
	if st.Ready && u.staged != "" && u.stagedVersion == st.Latest && u.stagedSHA256 != "" && fileSHA256Matches(u.staged, u.stagedSHA256) {
		u.mu.Unlock()
		return nil
	}
	if !st.Available {
		u.mu.Unlock()
		return errors.New("没有可用的新版本")
	}
	name := selectReleaseAsset(u.release, runtime.GOOS, runtime.GOARCH)
	if name == "" {
		u.mu.Unlock()
		return errors.New("当前系统平台暂不支持自动更新")
	}
	u.status.Downloading = true
	u.status.Progress = 0
	u.status.DownloadedBytes = 0
	u.status.TotalBytes = 0
	u.status.Error = ""
	u.status.Ready = false
	u.status.AutoApplyOnQuit = false
	u.status.StagedVersion = ""
	onChange := u.OnChange
	snap := u.status
	u.mu.Unlock()
	if onChange != nil {
		onChange(snap)
	}

	fail := func(err error) error {
		u.set(func(s *Status) { s.Downloading = false; s.Error = err.Error() })
		return err
	}
	a, ok := u.asset(name)
	if !ok {
		return fail(fmt.Errorf("新版本没有 %s 安装包", name))
	}
	if a.Size > 0 {
		u.set(func(s *Status) { s.TotalBytes = a.Size })
	}
	sumsA, ok1 := u.asset("SHA256SUMS")
	sigA, ok2 := u.asset("SHA256SUMS.sig")
	if !ok1 || !ok2 {
		return fail(errors.New("新版本缺少签名文件，已拒绝更新"))
	}
	u.mu.Lock()
	relSnap := u.release
	feedURL := ""
	if relSnap != nil {
		feedURL = relSnap.Feed
	}
	u.mu.Unlock()
	a = enrichedAsset(relSnap, a)
	sumsA = enrichedAsset(relSnap, sumsA)
	sigA = enrichedAsset(relSnap, sigA)
	table, err := u.fetchVerifiedSums(ctx, st.Latest, sumsA, sigA, feedURL)
	if err != nil {
		return fail(err)
	}
	want := table[name]
	if want == "" {
		return fail(fmt.Errorf("签名清单中没有 %s", name))
	}
	if err := os.MkdirAll(u.Dir, 0o755); err != nil {
		return fail(err)
	}
	staged := filepath.Join(u.Dir, name)
	// Reuse an already verified staged file on disk without hitting the network again.
	if fileSHA256Matches(staged, want) {
		u.finishStaged(st.Latest, name, staged, want)
		return nil
	}
	// Stage downloads into a unique temp file per attempt so concurrent checks,
	// manual retries, or secondary instances cannot delete each other's .part file
	// mid-flight and cause os.Rename "no such file" failures (#539).
	tmpFile, err := os.CreateTemp(u.Dir, name+".part.*")
	if err != nil {
		return fail(err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)
	lastPct := -1
	var lastNotify time.Time
	err = u.downloadVerifiedToFileAny(ctx, assetURLs(a), tmpPath, maxBinaryBytes, want, func(n int64) {
		pct := 0
		if a.Size > 0 {
			pct = int(n * 100 / a.Size)
			if pct > 100 {
				pct = 100
			}
		}
		// #249, #255, #634: notify when percentage changes OR every 500ms so
		// slow downloads below 1% still report live byte progress instead of
		// looking frozen at 0%, while throttling fast downloads to >=120ms.
		now := time.Now()
		pctChanged := pct != lastPct
		if !pctChanged {
			if lastNotify.IsZero() || now.Sub(lastNotify) < 500*time.Millisecond {
				return
			}
		} else if pct > 0 && pct < 100 && !lastNotify.IsZero() && now.Sub(lastNotify) < 120*time.Millisecond {
			return
		}
		lastPct = pct
		lastNotify = now
		u.set(func(s *Status) {
			s.Progress = pct
			s.DownloadedBytes = n
			if a.Size > 0 {
				s.TotalBytes = a.Size
			}
		})
	})
	if err != nil {
		return fail(err)
	}
	_ = os.Chmod(tmpPath, 0o755)
	_ = os.Remove(staged)
	if err := os.Rename(tmpPath, staged); err != nil {
		// Another instance may have concurrently finished staging the identical verified file.
		if fileSHA256Matches(staged, want) {
			u.finishStaged(st.Latest, name, staged, want)
			return nil
		}
		return fail(err)
	}
	u.finishStaged(st.Latest, name, staged, want)
	return nil
}

func (u *Updater) finishStaged(ver, name, staged, sha string) {
	mode := u.currentMode()
	u.mu.Lock()
	u.staged = staged
	u.stagedVersion = ver
	u.stagedSHA256 = sha
	u.mu.Unlock()
	ps := u.updateState(func(s *persistedState) {
		s.StagedVersion = ver
		s.StagedAsset = name
		s.StagedPath = staged
		s.StagedSHA256 = sha
		if s.AutoFailVersion == ver {
			s.AutoFailVersion = ""
			s.AutoFailCount = 0
			s.AutoFailAt = ""
			s.NextRetryAt = ""
		}
	})
	applyFailed := ps.ApplyFailedVersion == ver
	u.set(func(s *Status) {
		s.Downloading = false
		s.Progress = 100
		if s.TotalBytes > 0 {
			s.DownloadedBytes = s.TotalBytes
		}
		s.Ready = true
		s.Error = ""
		s.StagedVersion = ver
		s.AutoMode = mode
		s.ApplyFailed = applyFailed
		s.AutoApplyOnQuit = mode == AutoModeAuto && !applyFailed
		s.AutoDeferredUntil = ""
	})
}

func releaseMetadataChanged(prevFeed, prevETag, curFeed, curETag string, prevRel, curRel *Release) bool {
	if curRel == nil {
		return false
	}
	if prevFeed == curFeed && prevETag != "" && curETag != "" && prevETag != curETag {
		return true
	}
	if prevRel == nil {
		return false
	}
	if strings.TrimPrefix(strings.TrimSpace(prevRel.Tag), "v") != strings.TrimPrefix(strings.TrimSpace(curRel.Tag), "v") {
		return true
	}
	return releaseIntegritySignature(prevRel) != releaseIntegritySignature(curRel)
}

func releaseIntegritySignature(rel *Release) string {
	if rel == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(rel.Published))
	for _, name := range []string{"SHA256SUMS", "SHA256SUMS.sig", selectReleaseAsset(rel, runtime.GOOS, runtime.GOARCH)} {
		if name == "" {
			continue
		}
		b.WriteByte('|')
		b.WriteString(name)
		for _, a := range rel.Assets {
			if a.Name == name {
				b.WriteByte('=')
				b.WriteString(strconv.FormatInt(a.Size, 10))
				b.WriteByte(',')
				b.WriteString(strings.TrimSpace(a.URL))
				for _, m := range a.Mirrors {
					b.WriteByte(',')
					b.WriteString(strings.TrimSpace(m))
				}
				break
			}
		}
	}
	return b.String()
}

func urlOriginKey(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

func isOfficialOrigin(origin, feedOrigin string) bool {
	if origin == "" {
		return false
	}
	if feedOrigin != "" && origin == feedOrigin {
		return true
	}
	return strings.HasSuffix(origin, "://handraw-style.com") || strings.HasSuffix(origin, ".handraw-style.com")
}

// metadataMirrorPairs pairs SHA256SUMS and SHA256SUMS.sig URLs by mirror origin
// so the updater NEVER mixes SHA256SUMS from mirror A with SHA256SUMS.sig from
// mirror B, and prefers the atomically-synced official origin (handraw-style.com
// / feed origin) before third-party CDN mirrors like AtomGit whose edge cache can
// serve a stale SHA256SUMS.sig after a multi-platform release republish (#952).
func metadataMirrorPairs(sumsA, sigA Asset, feedURL string) [][2]string {
	sumsURLs := assetURLs(sumsA)
	sigURLs := assetURLs(sigA)
	if len(sumsURLs) == 0 || len(sigURLs) == 0 {
		return nil
	}
	sigByOrigin := map[string]string{}
	for _, u := range sigURLs {
		if orig := urlOriginKey(u); orig != "" {
			if _, exists := sigByOrigin[orig]; !exists {
				sigByOrigin[orig] = u
			}
		}
	}
	feedOrigin := urlOriginKey(feedURL)
	var official, other, githubPairs [][2]string
	seen := map[[2]string]bool{}
	for _, su := range sumsURLs {
		orig := urlOriginKey(su)
		gu, ok := sigByOrigin[orig]
		if !ok {
			continue
		}
		pair := [2]string{su, gu}
		if seen[pair] {
			continue
		}
		seen[pair] = true
		switch {
		case isOfficialOrigin(orig, feedOrigin):
			official = append(official, pair)
		case isGitHubDownloadURL(su):
			githubPairs = append(githubPairs, pair)
		default:
			other = append(other, pair)
		}
	}
	out := make([][2]string, 0, len(official)+len(other)+len(githubPairs)+1)
	out = append(out, official...)
	out = append(out, other...)
	out = append(out, githubPairs...)
	if len(out) == 0 {
		out = append(out, [2]string{sumsURLs[0], sigURLs[0]})
	}
	return out
}

func isOfficialReleaseFeedOrURL(rel *Release, a Asset) bool {
	ghRepo := strings.ToLower(Repo)
	if rel != nil {
		feed := strings.ToLower(strings.TrimSpace(rel.Feed))
		if strings.HasPrefix(feed, "https://handraw-style.com/static/client/") ||
			strings.HasPrefix(feed, "https://api.atomgit.com/api/v5/repos/yang0/handraw-client/") ||
			strings.HasPrefix(feed, "https://api.github.com/repos/"+ghRepo+"/") {
			return true
		}
	}
	for _, raw := range append([]string{a.URL}, a.Mirrors...) {
		low := strings.ToLower(strings.TrimSpace(raw))
		if strings.HasPrefix(low, "https://handraw-style.com/static/client/") ||
			strings.HasPrefix(low, "https://atomgit.com/yang0/handraw-client/releases/download/") ||
			strings.HasPrefix(low, "https://github.com/"+ghRepo+"/releases/download/") {
			return true
		}
	}
	return false
}

// enrichedAsset ensures official release downloads always retain the full
// domestic-first mirror fallback chain (handraw-style.com + atomgit.com +
// github.com), even when Check() fell back to the GitHub/AtomGit API feeds
// (whose JSON responses omit mirrors[]) or when latest.json omits AtomGit from
// SHA256SUMS/SHA256SUMS.sig to shield <0.7.0 clients. Non-official / test
// server URLs are returned unchanged.
func enrichedAsset(rel *Release, a Asset) Asset {
	if rel == nil || strings.TrimSpace(rel.Tag) == "" || strings.TrimSpace(a.Name) == "" {
		return a
	}
	if !isOfficialReleaseFeedOrURL(rel, a) {
		return a
	}
	tag := strings.TrimSpace(rel.Tag)
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	escTag := url.PathEscape(tag)
	escName := url.PathEscape(strings.TrimSpace(a.Name))
	officialURL := "https://handraw-style.com/static/client/" + escTag + "/" + escName
	atomgitURL := "https://atomgit.com/yang0/handraw-client/releases/download/" + escTag + "/" + escName
	githubURL := "https://github.com/" + Repo + "/releases/download/" + escTag + "/" + escName

	var extras []string
	if a.Name == "SHA256SUMS" || a.Name == "SHA256SUMS.sig" {
		// Official origin first (atomically synced), AtomGit domestic fallback
		// second (strictly verified via ed25519 in fetchVerifiedSums), GitHub last.
		extras = []string{officialURL, atomgitURL, githubURL}
	} else {
		// Domestic CDN mirrors first, GitHub last.
		extras = []string{atomgitURL, officialURL, githubURL}
	}

	seen := map[string]bool{}
	merged := make([]string, 0, len(a.Mirrors)+len(extras)+1)
	add := func(raw string) {
		u := strings.TrimSpace(raw)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		merged = append(merged, u)
	}
	for _, m := range a.Mirrors {
		add(m)
	}
	if a.URL != "" && !isGitHubDownloadURL(a.URL) {
		add(a.URL)
	}
	for _, e := range extras {
		add(e)
	}
	if a.URL != "" {
		add(a.URL)
	}
	out := a
	out.Mirrors = merged
	return out
}

func summarizeMirrorFetchErrors(errs []string, lastErr error) error {
	if len(errs) <= 1 {
		return lastErr
	}
	return fmt.Errorf("所有镜像下载失败（%s）", strings.Join(errs, "; "))
}

// fetchVerifiedSums downloads SHA256SUMS and SHA256SUMS.sig as a coupled pair
// from each mirror in order and strictly verifies the ed25519 signature via
// VerifySums. If one mirror serves a stale/corrupted pair or HTTP 200 HTML
// error page, it fails over to the next mirror while remaining 100% fail-closed
// (never weakening or bypassing ed25519 signature verification) (#952).
func (u *Updater) fetchVerifiedSums(ctx context.Context, version string, sumsA, sigA Asset, feedURL string) (map[string]string, error) {
	pairs := metadataMirrorPairs(sumsA, sigA, feedURL)
	if len(pairs) == 0 {
		return nil, errors.New("缺少签名清单下载地址")
	}
	var lastFetchErr error
	var fetchErrs []string
	var lastVerifyErr error
	for _, pair := range pairs {
		if ctx.Err() != nil {
			break
		}
		sums, err := u.getLimit(ctx, pair[0], maxMetadataBytes, nil)
		if err != nil {
			lastFetchErr = err
			fetchErrs = append(fetchErrs, hostOf(pair[0])+": "+err.Error())
			continue
		}
		sig, err := u.getLimit(ctx, pair[1], maxSigBytes, nil)
		if err != nil {
			lastFetchErr = err
			fetchErrs = append(fetchErrs, hostOf(pair[1])+": "+err.Error())
			continue
		}
		table, err := VerifySums(version, sums, sig, PublicKey)
		if err == nil {
			return table, nil
		}
		// Never retry missing/invalid local public key across mirrors.
		if PublicKey == "" {
			return nil, err
		}
		lastVerifyErr = err
	}
	if lastVerifyErr != nil {
		return nil, lastVerifyErr
	}
	if lastFetchErr != nil {
		return nil, summarizeMirrorFetchErrors(fetchErrs, lastFetchErr)
	}
	return nil, errors.New("签名校验失败，已拒绝此更新")
}

func (u *Updater) downloadVerifiedToFileAny(ctx context.Context, urls []string, dstPath string, maxBytes int64, wantSHA256 string, progress func(int64)) error {
	var lastErr error
	var fetchErrs []string
	var hashMismatch bool
	for _, target := range urls {
		_ = os.Remove(dstPath)
		gotHash, err := u.downloadToFile(ctx, target, dstPath, maxBytes, progress)
		if err != nil {
			lastErr = err
			fetchErrs = append(fetchErrs, hostOf(target)+": "+err.Error())
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if strings.EqualFold(gotHash, wantSHA256) {
			return nil
		}
		_ = os.Remove(dstPath)
		hashMismatch = true
		lastErr = errors.New("安装包校验失败，已丢弃")
	}
	if hashMismatch {
		return errors.New("安装包校验失败，已丢弃")
	}
	if lastErr == nil {
		lastErr = errors.New("缺少安装包下载地址")
	}
	return summarizeMirrorFetchErrors(fetchErrs, lastErr)
}

func (u *Updater) getLimitAny(ctx context.Context, urls []string, maxBytes int64, progress func(int64)) ([]byte, error) {
	var lastErr error
	for _, target := range urls {
		b, err := u.getLimit(ctx, target, maxBytes, progress)
		if err == nil {
			return b, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	if lastErr == nil {
		lastErr = errors.New("缺少下载地址")
	}
	return nil, lastErr
}

func (u *Updater) downloadToFileAny(ctx context.Context, urls []string, dstPath string, maxBytes int64, progress func(int64)) (string, error) {
	var lastErr error
	for _, target := range urls {
		_ = os.Remove(dstPath)
		h, err := u.downloadToFile(ctx, target, dstPath, maxBytes, progress)
		if err == nil {
			return h, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	if lastErr == nil {
		lastErr = errors.New("缺少安装包下载地址")
	}
	return "", lastErr
}

func (u *Updater) getLimit(ctx context.Context, url string, maxBytes int64, progress func(int64)) ([]byte, error) {
	stall := u.stallTimeout()
	reqCtx, cancelReq := context.WithCancel(ctx)
	defer cancelReq()

	// Guard against hung response headers and stalled response bodies so
	// fetchVerifiedSums / getLimitAny fail over promptly to the next mirror
	// instead of blocking up to the 30-minute u.HTTP client timeout.
	var stalled sync.Mutex
	isStalled := false
	timer := time.AfterFunc(stall, func() {
		stalled.Lock()
		isStalled = true
		stalled.Unlock()
		cancelReq()
	})
	defer timer.Stop()

	resp, err := netutil.DoWithRetry(reqCtx, u.HTTP, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(reqCtx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "handraw-client/"+u.Version)
		return req, nil
	})
	if err != nil {
		stalled.Lock()
		s := isStalled
		stalled.Unlock()
		if s {
			return nil, fmt.Errorf("连接或响应超时（>%s）", stall)
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("下载失败：%d", resp.StatusCode)
	}
	if maxBytes > 0 && resp.ContentLength > maxBytes {
		return nil, fmt.Errorf("下载内容超过体积上限（%d 字节）", maxBytes)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-reqCtx.Done():
			_ = resp.Body.Close()
		case <-done:
		}
	}()

	var buf bytes.Buffer
	var n int64
	chunk := make([]byte, 64<<10)
	for {
		timer.Reset(stall)
		k, err := resp.Body.Read(chunk)
		if k > 0 {
			n += int64(k)
			if maxBytes > 0 && n > maxBytes {
				return nil, fmt.Errorf("下载内容超过体积上限（%d 字节）", maxBytes)
			}
			buf.Write(chunk[:k])
			if progress != nil {
				progress(n)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			stalled.Lock()
			s := isStalled
			stalled.Unlock()
			if s {
				return nil, fmt.Errorf("下载停滞超过 %s，已切换镜像", stall)
			}
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

const defaultDownloadStallTimeout = 45 * time.Second

func (u *Updater) stallTimeout() time.Duration {
	if u.DownloadStallTimeout > 0 {
		return u.DownloadStallTimeout
	}
	return defaultDownloadStallTimeout
}

// downloadToFile streams url directly to dstPath while computing SHA-256 and
// enforcing maxBytes, avoiding holding large installers in memory (#176).
// Aborts and returns an error if no bytes arrive within stallTimeout so the
// caller can promptly fail over to the next mirror (#634).
func (u *Updater) downloadToFile(ctx context.Context, url, dstPath string, maxBytes int64, progress func(int64)) (string, error) {
	stall := u.stallTimeout()
	reqCtx, cancelReq := context.WithCancel(ctx)
	defer cancelReq()

	// Guard against both hung response headers and stalled response bodies.
	var stalled sync.Mutex
	isStalled := false
	timer := time.AfterFunc(stall, func() {
		stalled.Lock()
		isStalled = true
		stalled.Unlock()
		cancelReq()
	})
	defer timer.Stop()

	resp, err := netutil.DoWithRetry(reqCtx, u.HTTP, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(reqCtx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "handraw-client/"+u.Version)
		return req, nil
	})
	if err != nil {
		stalled.Lock()
		s := isStalled
		stalled.Unlock()
		if s {
			return "", fmt.Errorf("连接或响应超时（>%s）", stall)
		}
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("下载失败：%d", resp.StatusCode)
	}
	if maxBytes > 0 && resp.ContentLength > maxBytes {
		return "", fmt.Errorf("安装包超过体积上限（%d 字节）", maxBytes)
	}
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return "", err
	}
	// Close resp.Body when stall timer fires so a blocked Read unblocks immediately.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-reqCtx.Done():
			_ = resp.Body.Close()
		case <-done:
		}
	}()

	h := sha256.New()
	var n int64
	chunk := make([]byte, 64<<10)
	for {
		timer.Reset(stall)
		k, rerr := resp.Body.Read(chunk)
		if k > 0 {
			n += int64(k)
			if maxBytes > 0 && n > maxBytes {
				out.Close()
				return "", fmt.Errorf("安装包超过体积上限（%d 字节）", maxBytes)
			}
			if _, werr := out.Write(chunk[:k]); werr != nil {
				out.Close()
				return "", werr
			}
			_, _ = h.Write(chunk[:k])
			if progress != nil {
				progress(n)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			stalled.Lock()
			s := isStalled
			stalled.Unlock()
			if s {
				return "", fmt.Errorf("下载停滞超过 %s，已切换镜像", stall)
			}
			return "", rerr
		}
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Apply swaps the running program for the staged one. The caller restarts.
// Safe to call from both manual "重启升级" and graceful-exit ApplyIfReady: once
// a swap succeeds, subsequent calls in the same process return immediately so
// the exiting process never re-renames the already-replaced binary (#192).
func (u *Updater) Apply() (string, error) {
	u.applyMu.Lock()
	defer u.applyMu.Unlock()

	u.mu.Lock()
	if u.applied {
		exe := u.appliedExe
		u.mu.Unlock()
		return exe, nil
	}
	staged := u.staged
	ver := u.stagedVersion
	execFn := u.executableFn
	u.mu.Unlock()

	if staged == "" {
		return "", errors.New("没有已下载的更新")
	}
	// If the staged binary was purged by AV/cache cleanup after download, clear
	// stale Ready state so the UI immediately lets the user re-download (#541).
	if stInfo, sErr := os.Stat(staged); sErr != nil || stInfo.IsDir() || stInfo.Size() == 0 {
		u.mu.Lock()
		u.staged = ""
		u.stagedVersion = ""
		u.stagedSHA256 = ""
		u.status.Ready = false
		u.status.AutoApplyOnQuit = false
		u.status.StagedVersion = ""
		st := u.status
		onChange := u.OnChange
		u.mu.Unlock()
		u.updateState(func(s *persistedState) {
			s.StagedVersion = ""
			s.StagedAsset = ""
			s.StagedPath = ""
			s.StagedSHA256 = ""
		})
		if onChange != nil {
			onChange(st)
		}
		return "", errors.New("已下载的更新文件已被系统或安全软件清理，请点击「重新下载更新」")
	}
	if execFn == nil {
		execFn = os.Executable
	}
	exe, err := execFn()
	if err != nil {
		return "", err
	}
	if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
		exe = resolved
	}
	var targetExe string
	if runtime.GOOS == "darwin" {
		targetExe, err = applyMac(exe, staged)
	} else {
		targetExe, err = applyWindowsOrDirect(exe, staged)
	}
	if err != nil {
		return "", err
	}

	u.mu.Lock()
	u.applied = true
	u.appliedExe = targetExe
	u.staged = ""
	u.stagedVersion = ""
	u.stagedSHA256 = ""
	u.status.Ready = false
	u.status.AutoApplyOnQuit = false
	u.status.ApplyFailed = false
	u.status.StagedVersion = ""
	st := u.status
	onChange := u.OnChange
	u.mu.Unlock()

	u.updateState(func(s *persistedState) {
		s.StagedVersion = ""
		s.StagedAsset = ""
		s.StagedPath = ""
		s.StagedSHA256 = ""
		if ver != "" && s.ApplyFailedVersion == ver {
			s.ApplyFailedVersion = ""
		}
	})
	if onChange != nil {
		onChange(st)
	}
	return targetExe, nil
}

// applyWindowsOrDirect moves the running binary aside and copies the staged
// binary into place. If the default ".old" backup path is locked by a previous
// process or antivirus scanner, it retries briefly and falls back to a
// PID-qualified backup name so the swap can still succeed (#192, #202).
func applyWindowsOrDirect(exe, staged string) (string, error) {
	// If the running binary was moved/removed from disk (e.g. cleaned from Downloads
	// while running), there is nothing to rename aside (#262).
	if _, statErr := os.Stat(exe); errors.Is(statErr, os.ErrNotExist) {
		if _, dirErr := os.Stat(filepath.Dir(exe)); dirErr != nil {
			return "", errors.New("替换程序失败：原程序文件或所在文件夹已被移动/删除，请从官网重新下载安装包")
		}
		if err := copyFile(staged, exe, 0o755); err != nil {
			return "", fmt.Errorf("替换程序失败：%w", err)
		}
		return exe, nil
	}
	old := exe + ".old"
	var lastErr error
	renamed := false
	backoffs := []time.Duration{0, 200 * time.Millisecond, 500 * time.Millisecond, 1 * time.Second}
	for i, wait := range backoffs {
		if wait > 0 {
			time.Sleep(wait)
		}
		_ = os.Remove(old)
		if err := replaceFile(exe, old); err == nil {
			renamed = true
			break
		} else if errors.Is(err, os.ErrNotExist) {
			// Disappeared mid-flight; fall through to direct copy if directory exists.
			if _, dirErr := os.Stat(filepath.Dir(exe)); dirErr == nil {
				if cErr := copyFile(staged, exe, 0o755); cErr == nil {
					return exe, nil
				} else {
					lastErr = cErr
					break
				}
			}
			return "", errors.New("替换程序失败：原程序文件或所在文件夹已被移动/删除，请从官网重新下载安装包")
		} else {
			fallbackOld := fmt.Sprintf("%s.old.%d", exe, os.Getpid())
			if i > 0 {
				fallbackOld = fmt.Sprintf("%s.old.%d.%d", exe, os.Getpid(), i)
			}
			_ = os.Remove(fallbackOld)
			if err2 := replaceFile(exe, fallbackOld); err2 == nil {
				old = fallbackOld
				renamed = true
				break
			} else {
				lastErr = err2
			}
		}
	}
	if !renamed {
		if os.IsPermission(lastErr) {
			return "", fmt.Errorf("替换程序失败：当前安装目录没有写入权限（如在 Program Files 下或被安全软件拦截），请移至用户目录或暂时放行杀软后重试（%v）", lastErr)
		}
		return "", fmt.Errorf("替换程序失败：%w", lastErr)
	}
	var copyErr error
	copyBackoffs := []time.Duration{0, 250 * time.Millisecond, 600 * time.Millisecond, 1200 * time.Millisecond}
	for _, wait := range copyBackoffs {
		if wait > 0 {
			time.Sleep(wait)
		}
		copyErr = copyFile(staged, exe, 0o755)
		if copyErr == nil {
			break
		}
	}
	if copyErr != nil {
		_ = replaceFile(old, exe)
		if os.IsPermission(copyErr) {
			return "", fmt.Errorf("替换程序失败：写入新程序被拒绝（可能被安全软件拦截或目录只读），请放行杀软或前往官网直接覆盖安装（%v）", copyErr)
		}
		return "", fmt.Errorf("替换程序失败：%w", copyErr)
	}
	return exe, nil
}

// applyMac replaces the .app bundle from a zip that contains "手绘风.app/…".
func applyMac(exe, staged string) (string, error) {
	// exe is …/X.app/Contents/MacOS/handraw
	app := exe
	for i := 0; i < 3; i++ {
		app = filepath.Dir(app)
	}
	if !strings.HasSuffix(app, ".app") {
		// Not a bundle (dev run): replace the binary from the zip's binary.
		return exe, errors.New("开发运行方式不支持自动更新")
	}
	if strings.Contains(filepath.ToSlash(app), "/AppTranslocation/") {
		return "", errors.New("当前应用运行在 macOS 临时只读沙箱（App Translocation）中，无法自动替换；请先将「手绘风.app」拖入「应用程序」文件夹后重新打开再升级")
	}
	if strings.HasPrefix(filepath.ToSlash(app), "/Volumes/") {
		return "", fmt.Errorf("当前应用正从只读磁盘映像运行（%s），无法自动替换；请先将「手绘风.app」拖入「应用程序」文件夹后重新打开再升级", redactHomePath(app))
	}
	appDisplay := redactHomePath(app)
	tmp := app + ".new"
	_ = os.RemoveAll(tmp)
	if err := unzipBundle(staged, tmp); err != nil {
		if isPermissionOrReadOnlyErr(err) {
			return "", fmt.Errorf("无法写入目录（%s，macOS 权限限制）：请在「系统设置 → 隐私与安全性 → App 管理」中允许「手绘风」，或点击手动下载覆盖安装（%v）", appDisplay, err)
		}
		return "", fmt.Errorf("解压更新包失败（%s）：%w", appDisplay, err)
	}
	entries, _ := os.ReadDir(tmp)
	var inner string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".app") {
			inner = filepath.Join(tmp, e.Name())
		}
	}
	if inner == "" {
		return "", errors.New("更新包中没有 .app")
	}
	targetExe := filepath.Join(app, "Contents", "MacOS", filepath.Base(exe))
	innerExe := filepath.Join(inner, "Contents", "MacOS", filepath.Base(exe))
	_ = os.Chmod(innerExe, 0o755)
	old := app + ".old"
	_ = os.RemoveAll(old)
	if err := os.Rename(app, old); err != nil {
		_ = os.RemoveAll(tmp)
		if isPermissionOrReadOnlyErr(err) {
			return "", fmt.Errorf("替换「%s」被系统拒绝（macOS 权限限制）：请在「系统设置 → 隐私与安全性 → App 管理」中允许「手绘风」，或前往官网下载新版覆盖安装（%v）", appDisplay, err)
		}
		return "", fmt.Errorf("替换「%s」失败：%w", appDisplay, err)
	}
	if err := os.Rename(inner, app); err != nil {
		_ = os.Rename(old, app)
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("写入新版本到「%s」失败：%w", appDisplay, err)
	}
	_ = os.RemoveAll(tmp)
	_ = os.RemoveAll(old)
	// Clear quarantine xattr on macOS so Gatekeeper does not re-prompt after in-app self-update (#472).
	if runtime.GOOS == "darwin" {
		_ = exec.Command("xattr", "-dr", "com.apple.quarantine", app).Run()
	}
	return targetExe, nil
}

func redactHomePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	slashP := filepath.ToSlash(p)
	slashHome := strings.TrimRight(filepath.ToSlash(home), "/")
	if slashHome != "" && strings.HasPrefix(slashP, slashHome+"/") {
		return "~" + slashP[len(slashHome):]
	}
	return p
}

func isPermissionOrReadOnlyErr(err error) bool {
	if err == nil {
		return false
	}
	if os.IsPermission(err) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "permission denied") ||
		strings.Contains(low, "operation not permitted") ||
		strings.Contains(low, "read-only file system")
}

func unzipBundle(zipPath, dst string) error {
	return unzipBundleWithLimits(zipPath, dst, maxUnzipTotalBytes, maxUnzipFileBytes, maxUnzipFiles)
}

func isWithinDir(root, candidate string) bool {
	cleanRoot := filepath.Clean(root)
	cleanCand := filepath.Clean(candidate)
	if cleanCand == cleanRoot {
		return true
	}
	return strings.HasPrefix(cleanCand, cleanRoot+string(os.PathSeparator))
}

// ensureNoSymlinkEscape verifies that no existing path segment between root and
// target is a symlink, preventing zip entries from writing outside root via an
// earlier symlink entry (#176).
func ensureNoSymlinkEscape(root, target string) error {
	cleanRoot := filepath.Clean(root)
	rel, err := filepath.Rel(cleanRoot, filepath.Clean(target))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return errors.New("更新包含有非法路径")
	}
	if rel == "." {
		return nil
	}
	cur := cleanRoot
	parts := strings.Split(rel, string(os.PathSeparator))
	for _, seg := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, seg)
		if info, err := os.Lstat(cur); err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return errors.New("更新包路径经过符号链接，已拒绝")
			}
		}
	}
	return nil
}

func unzipBundleWithLimits(zipPath, dst string, maxTotal, maxFile int64, maxFiles int) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	if maxFiles > 0 && len(r.File) > maxFiles {
		return fmt.Errorf("更新包文件数量超过上限（%d）", maxFiles)
	}
	cleanDst := filepath.Clean(dst)
	if err := os.MkdirAll(cleanDst, 0o755); err != nil {
		return err
	}
	var totalWritten int64
	for _, f := range r.File {
		target := filepath.Join(cleanDst, filepath.FromSlash(f.Name))
		if !isWithinDir(cleanDst, target) || target == cleanDst {
			return errors.New("更新包含有非法路径")
		}
		if err := ensureNoSymlinkEscape(cleanDst, target); err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if f.Mode()&os.ModeSymlink != 0 {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			linkBytes, err := io.ReadAll(io.LimitReader(rc, 4096+1))
			rc.Close()
			if err != nil {
				return err
			}
			if len(linkBytes) > 4096 {
				return errors.New("更新包符号链接目标过长")
			}
			linkTarget := strings.TrimSpace(string(linkBytes))
			if linkTarget == "" || filepath.IsAbs(linkTarget) || strings.HasPrefix(linkTarget, `\`) {
				return errors.New("更新包含有越界符号链接")
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(target), filepath.FromSlash(linkTarget)))
			if !isWithinDir(cleanDst, resolved) {
				return errors.New("更新包含有越界符号链接")
			}
			_ = os.Remove(target)
			if err := os.Symlink(linkTarget, target); err != nil {
				return err
			}
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode()|0o600)
		if err != nil {
			rc.Close()
			return err
		}
		limit := maxFile
		if maxTotal > 0 {
			rem := maxTotal - totalWritten
			if rem < 0 {
				rem = 0
			}
			if limit <= 0 || rem < limit {
				limit = rem
			}
		}
		var n int64
		if limit > 0 {
			n, err = io.Copy(out, io.LimitReader(rc, limit+1))
			if err == nil && n > limit {
				err = errors.New("更新包解压体积超过上限")
			}
		} else {
			n, err = io.Copy(out, rc)
		}
		rc.Close()
		cerr := out.Close()
		if err != nil {
			return err
		}
		if cerr != nil {
			return cerr
		}
		totalWritten += n
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// CleanupOld removes previous program backups (.old and .old.<pid>) left by
// Apply on Windows (#192).
func CleanupOld() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cleanupOldFor(exe)
}

func cleanupOldFor(exe string) {
	_ = os.Remove(exe + ".old")
	_ = os.Remove(exe + ".blocked")
	dir := filepath.Dir(exe)
	prefix := filepath.Base(exe) + ".old."
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasPrefix(e.Name(), prefix) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
